package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/build"
	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/dockertest"
)

type harness struct {
	app    *App
	out    *bytes.Buffer
	err    *bytes.Buffer
	home   string // the default profile's directory, $TAU_HOME
	repo   string
	env    map[string]string
	docker *dockertest.Docker
	tui    int // times the resolve screen ran
}

// newHarness runs the CLI against a temporary tau home holding base and
// runtime as config.yaml and config.runtime.yaml, and a fake docker.
func newHarness(t *testing.T, base, runtime string) *harness {
	t.Helper()
	h := &harness{out: &bytes.Buffer{}, err: &bytes.Buffer{}, home: realDir(t), repo: t.TempDir(), docker: &dockertest.Docker{}}
	write(t, filepath.Join(h.repo, "Dockerfile"), "FROM scratch\n"+build.Marker+"\nCMD [\"x\"]\n")
	if base != "" {
		write(t, filepath.Join(h.home, "config.yaml"), base)
	}
	if runtime != "" {
		write(t, filepath.Join(h.home, "config.runtime.yaml"), runtime)
	}
	h.env = map[string]string{"HOME": realDir(t), "TAU_HOME": h.home, "TAU_REPO": h.repo}
	h.app = &App{
		Stdout: h.out, Stderr: h.err,
		LookupEnv: func(k string) (string, bool) {
			v, ok := h.env[k]
			return v, ok
		},
		Interactive: true,
		Docker:      h.docker,
		Resolve: func(c *config.Config) error {
			h.tui++
			for _, n := range c.Diff().Undecided() {
				act := config.Promote
				if slices.Contains(c.Diff().Changed, n) {
					act = config.Adopt
				}
				if err := c.Apply(n, act); err != nil {
					return err
				}
			}
			_, err := c.Settle()
			return err
		},
	}
	return h
}

// realDir is a temporary directory with symlinks resolved, as tau resolves them.
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// builds lists the args of each docker build.
func (h *harness) builds() [][]string {
	var out [][]string
	for _, c := range h.docker.Calls {
		if c[0] == "build" {
			out = append(out, c)
		}
	}
	return out
}

// dockerfile is the Dockerfile the first docker build read.
func (h *harness) dockerfile() string {
	for i, c := range h.docker.Calls {
		if c[0] == "build" {
			return h.docker.Stdin[i]
		}
	}
	return ""
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

const goodBase = "packages:\n  hello: {script: echo hi}\n  later: {script: echo later, needs: hello}\n"

func TestBuildRunsDockerWithTheAssembledDockerfile(t *testing.T) {
	h := newHarness(t, goodBase, "")
	if code := h.app.Run([]string{"build"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if len(h.builds()) != 1 {
		t.Fatalf("docker calls: %d", len(h.builds()))
	}
	args := strings.Join(h.builds()[0], " ")
	for _, want := range []string{"build -f - -t tau:latest", "--label " + build.LabelConfigHash + "=", h.repo} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q missing %q", args, want)
		}
	}
	df := h.dockerfile()
	if strings.Contains(df, build.Marker) || !strings.Contains(df, "# package: hello") || !strings.Contains(df, "# package: later") {
		t.Errorf("dockerfile wrong:\n%s", df)
	}
	if strings.Index(df, "# package: hello") > strings.Index(df, "# package: later") {
		t.Error("needs order not respected")
	}
}

func TestBuildLabelMatchesConfigHashOfThePlan(t *testing.T) {
	h := newHarness(t, goodBase, "")
	h.app.Run([]string{"build"})
	c, _ := config.Load(h.home)
	entries, _ := c.Resolve()
	if want := build.LabelConfigHash + "=" + build.ConfigHash(entries); !strings.Contains(strings.Join(h.builds()[0], " "), want) {
		t.Errorf("label not from the resolved plan: %v", h.builds()[0])
	}
}

func TestBuildPrintWritesDockerfileAndDoesNotCallDocker(t *testing.T) {
	h := newHarness(t, goodBase, "")
	if code := h.app.Run([]string{"build", "--print"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if len(h.builds()) != 0 {
		t.Error("docker ran")
	}
	if !strings.Contains(h.out.String(), "# package: hello") {
		t.Errorf("stdout:\n%s", h.out)
	}
}

func TestBuildPassesNoCache(t *testing.T) {
	h := newHarness(t, "", "")
	h.app.Run([]string{"build", "--no-cache"})
	if a := strings.Join(h.builds()[0], " "); !strings.Contains(a, "--no-cache") {
		t.Errorf("missing --no-cache in %q", a)
	}
}

func TestBuildTagFlag(t *testing.T) {
	h := newHarness(t, "", "")
	h.app.Run([]string{"build", "--tag", "tau:try"})
	if a := strings.Join(h.builds()[0], " "); !strings.Contains(a, "-t tau:try") || strings.Contains(a, "tau:latest") {
		t.Errorf("args: %s", a)
	}
}

func TestBuildDriftInteractiveRunsResolveThenBuildsTheResolvedConfig(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	if code := h.app.Run([]string{"build"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if h.tui != 1 {
		t.Errorf("resolve ran %d times", h.tui)
	}
	if !strings.Contains(h.dockerfile(), "# package: r") {
		t.Errorf("promoted package missing from the build:\n%s", h.dockerfile())
	}
}

func TestBuildDriftNonInteractiveFailsBeforeDocker(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	h.app.Interactive = false
	if code := h.app.Run([]string{"build"}); code == 0 {
		t.Fatal("want failure")
	}
	if len(h.builds()) != 0 || h.tui != 0 {
		t.Error("must not build or prompt")
	}
	for _, want := range []string{"r", "--ignore-drift", "tau packages resolve"} {
		if !strings.Contains(h.err.String(), want) {
			t.Errorf("stderr missing %q: %s", want, h.err)
		}
	}
}

func TestBuildIgnoreDriftBuildsFromConfigYamlOnly(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	h.app.Interactive = false
	if code := h.app.Run([]string{"build", "--ignore-drift"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if strings.Contains(h.dockerfile(), "# package: r") || !strings.Contains(h.dockerfile(), "# package: a") {
		t.Errorf("runtime-only package leaked into the build:\n%s", h.dockerfile())
	}
}

func TestBuildResolveFailureStopsTheBuild(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	h.app.Resolve = func(*config.Config) error { return errors.New("boom") }
	if code := h.app.Run([]string{"build"}); code == 0 || len(h.builds()) != 0 {
		t.Errorf("code=%d docker=%d", code, len(h.builds()))
	}
	if !strings.Contains(h.err.String(), "boom") {
		t.Errorf("stderr: %s", h.err)
	}
}

func TestBuildDriftLeftAfterResolveStopsTheBuild(t *testing.T) {
	// The user quit the screen early: drift remains, so do not build.
	h := newHarness(t, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	h.app.Resolve = func(*config.Config) error { return nil }
	if code := h.app.Run([]string{"build"}); code == 0 || len(h.builds()) != 0 {
		t.Errorf("code=%d docker=%d", code, len(h.builds()))
	}
	if !strings.Contains(h.err.String(), "unresolved") {
		t.Errorf("stderr: %s", h.err)
	}
}

func TestBuildReportsConfigErrorsWithFileAndLine(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {run: x}\n", "")
	if code := h.app.Run([]string{"build"}); code == 0 || len(h.builds()) != 0 {
		t.Fatal("want failure")
	}
	if !strings.Contains(h.err.String(), "config.yaml:2") {
		t.Errorf("stderr: %s", h.err)
	}
}

func TestBuildDockerFailureGivesNonZeroExit(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Fail = "docker exploded"
	if code := h.app.Run([]string{"build"}); code == 0 {
		t.Error("want non-zero")
	}
	if !strings.Contains(h.err.String(), "docker exploded") {
		t.Errorf("stderr: %s", h.err)
	}
}

func TestBuildMissingMarkerIsAClearError(t *testing.T) {
	h := newHarness(t, "", "")
	write(t, filepath.Join(h.repo, "Dockerfile"), "FROM scratch\n")
	if code := h.app.Run([]string{"build"}); code == 0 {
		t.Fatal("want failure")
	}
	if !strings.Contains(h.err.String(), build.Marker) {
		t.Errorf("stderr: %s", h.err)
	}
}

func TestBuildMissingDockerfileNamesTheRepoDir(t *testing.T) {
	h := newHarness(t, "", "")
	os.Remove(filepath.Join(h.repo, "Dockerfile"))
	if code := h.app.Run([]string{"build"}); code == 0 {
		t.Fatal("want failure")
	}
	if !strings.Contains(h.err.String(), h.repo) {
		t.Errorf("stderr: %s", h.err)
	}
}

func TestPackagesListHasOneRowPerPackageWithItsAttributes(t *testing.T) {
	h := newHarness(t, goodBase, "")
	if code := h.app.Run([]string{"packages", "list"}); code != 0 {
		t.Fatal(h.err)
	}
	assertHasWords(t, rowOf(t, h.out.String(), "hello"), "hello", "root", "script")
	assertHasWords(t, rowOf(t, h.out.String(), "later"), "later", "root", "hello")
}

func TestPackagesListShowsAptPackagesAndTheUserTheyInstallAs(t *testing.T) {
	h := newHarness(t, "packages:\n  pg: {apt: [x]}\n  tool: {script: s, as: user, needs: [pg]}\n", "")
	h.app.Run([]string{"packages", "list"})
	assertHasWords(t, rowOf(t, h.out.String(), "pg"), "apt:", "x")
	assertHasWords(t, rowOf(t, h.out.String(), "tool"), "user")
}

func TestPackagesDiffNamesTheKindOfChange(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: s}\n", "packages:\n  a: {script: s}\n  r: {script: r}\n")
	h.app.Run([]string{"packages", "diff"})
	assertHasWords(t, rowOf(t, h.out.String(), "r"), "runtime-only")
}

func TestPackagesDiffShowsEachKindAndNeverChangesFiles(t *testing.T) {
	h := newHarness(t,
		"packages:\n  same: {script: s}\n  chg: {script: old}\n  late: {script: l}\n",
		"packages:\n  same: {script: s}\n  chg: {script: new}\n  run: {script: r}\n")
	before, _ := os.ReadFile(filepath.Join(h.home, "config.runtime.yaml"))
	if code := h.app.Run([]string{"packages", "diff"}); code != 0 {
		t.Fatal(h.err)
	}
	out := h.out.String()
	for _, want := range []string{"run", "chg", "late"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "same") {
		t.Errorf("unchanged package listed:\n%s", out)
	}
	after, _ := os.ReadFile(filepath.Join(h.home, "config.runtime.yaml"))
	if string(before) != string(after) {
		t.Error("diff changed a file")
	}
}

func TestPackagesDiffExitCodeFlagsDrift(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: s}\n", "packages:\n  a: {script: s}\n  r: {script: r}\n")
	if code := h.app.Run([]string{"packages", "diff", "--exit-code"}); code != 1 {
		t.Errorf("code %d", code)
	}
	h = newHarness(t, "packages:\n  a: {script: s}\n", "packages:\n  a: {script: s}\n")
	if code := h.app.Run([]string{"packages", "diff", "--exit-code"}); code != 0 {
		t.Errorf("code %d", code)
	}
}

func TestPackagesResolveRunsTheScreen(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: s}\n", "packages:\n  a: {script: s}\n  r: {script: r}\n")
	if code := h.app.Run([]string{"packages", "resolve"}); code != 0 {
		t.Fatal(h.err)
	}
	if h.tui != 1 {
		t.Error("screen did not run")
	}
}

func TestPackagesResolveNeedsATerminal(t *testing.T) {
	h := newHarness(t, "packages:\n  a: {script: s}\n", "packages:\n  a: {script: s}\n  r: {script: r}\n")
	h.app.Interactive = false
	if code := h.app.Run([]string{"packages", "resolve"}); code == 0 || h.tui != 0 {
		t.Errorf("code=%d tui=%d", code, h.tui)
	}
	if !strings.Contains(h.err.String(), "terminal") {
		t.Errorf("stderr: %s", h.err)
	}
}

func TestPackagesResolveWithNoDriftSaysSoAndSkipsTheScreen(t *testing.T) {
	h := newHarness(t, goodBase, "")
	if code := h.app.Run([]string{"packages", "resolve"}); code != 0 || h.tui != 0 {
		t.Errorf("code=%d tui=%d", code, h.tui)
	}
	if h.out.Len() != 0 {
		t.Errorf("stdout: %q", h.out)
	}
}

func TestUsageAndUnknownCommands(t *testing.T) {
	h := newHarness(t, "", "")
	if code := h.app.Run(nil); code != 0 || !strings.Contains(h.out.String(), "build") {
		t.Errorf("no args: code=%d out=%s", code, h.out)
	}
	for _, args := range [][]string{{"bogus"}, {"packages", "bogus"}, {"build", "--bogus"}, {"build", "extra"}} {
		h := newHarness(t, "", "")
		if code := h.app.Run(args); code != 1 {
			t.Errorf("%v: code %d", args, code)
		}
		if h.err.Len() == 0 {
			t.Errorf("%v: nothing on stderr", args)
		}
	}
	for _, a := range []string{"-h", "--help", "help"} {
		h := newHarness(t, "", "")
		if code := h.app.Run([]string{a}); code != 0 || h.out.Len() == 0 {
			t.Errorf("%s: code=%d", a, code)
		}
	}
}

func TestTauHomeDefaultsToDotTau(t *testing.T) {
	h := newHarness(t, "", "")
	delete(h.env, "TAU_HOME")
	if code := h.app.Run([]string{"profiles", "list"}); code != 0 {
		t.Fatal(h.err)
	}
	if got := h.app.p.Dir; got != filepath.Join(h.env["HOME"], ".tau") {
		t.Errorf("got %s", got)
	}
}

func TestBuildUsesWhatIsOnDiskAfterResolve(t *testing.T) {
	// The screen may change the files through its own Config. The build must
	// plan from a fresh read, not from the Config it passed to the screen.
	h := newHarness(t, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	h.app.Resolve = func(c *config.Config) error {
		other, err := config.Load(h.home)
		if err != nil {
			return err
		}
		if err := other.Apply("r", config.Promote); err != nil {
			return err
		}
		_, err = other.Settle()
		return err
	}
	if code := h.app.Run([]string{"build"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if !strings.Contains(h.dockerfile(), "# package: r") {
		t.Errorf("promoted package missing:\n%s", h.dockerfile())
	}
}
