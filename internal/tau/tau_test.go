package tau

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/build"
	"github.com/ossyrian/tau/internal/container"
	"github.com/ossyrian/tau/internal/dockertest"
)

const dockerfile = "FROM scratch\n" + build.Marker + "\n"

type fixture struct {
	t      *testing.T
	home   string
	stderr *strings.Builder
	docker *dockertest.Docker
	tau    *Tau
}

func newFixture(t *testing.T, configYAML string) *fixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	write(t, filepath.Join(repo, "Dockerfile"), dockerfile)
	write(t, filepath.Join(home, ".tau", "config.yaml"), configYAML)
	f := &fixture{t: t, home: home, stderr: &strings.Builder{}, docker: &dockertest.Docker{}}
	f.tau = Open(Options{
		Home: home, TauHome: filepath.Join(home, ".tau"), Repo: repo,
		ContainerName: "tau", ImageTag: "tau:latest", Ports: "8400", PiCmd: "pi",
		Docker: f.docker, Stderr: f.stderr,
	})
	return f
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) profile(name string) *Profile {
	f.t.Helper()
	p, err := f.tau.Profile(name)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) newProfile(name, configYAML string) *Profile {
	f.t.Helper()
	p, err := f.tau.Profiles.Create(name)
	if err != nil {
		f.t.Fatal(err)
	}
	write(f.t, filepath.Join(p.Dir, "config.yaml"), configYAML)
	return f.profile(name)
}

func (f *fixture) runArgs() []string {
	f.t.Helper()
	for _, c := range slices.Backward(f.docker.Calls) {
		if c[0] == "run" {
			return c
		}
	}
	f.t.Fatalf("no docker run in %v", f.docker.Did())
	return nil
}

func has(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		if slices.Equal(args[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}

func (f *fixture) skill(name string) string {
	dir := filepath.Join(f.home, ".agents", "skills", name)
	write(f.t, filepath.Join(dir, "SKILL.md"), "# "+name)
	return dir
}

func TestStatusGathersEverything(t *testing.T) {
	f := newFixture(t, "packages:\n  a: {script: sa}\nskills:\n  active: [voice]\n")
	f.skill("voice")
	write(t, filepath.Join(f.home, ".tau", "config.runtime.yaml"), "packages:\n  a: {script: changed}\n  b: {script: sb}\n")
	f.docker.Start()
	st := f.profile("").Status()
	if !st.Container.Running || st.Image != build.ImageMissing || st.Profile != "default" {
		t.Errorf("status %+v", st)
	}
	if len(st.Drift.Undecided()) != 2 || st.SkillsPending != 1 || len(st.Problems) != 0 {
		t.Errorf("status %+v", st)
	}
}

func TestStatusReportsProblemsAndKeepsGoing(t *testing.T) {
	f := newFixture(t, "packages: [nope]\n")
	f.docker.Fail = "Cannot connect to the Docker daemon"
	st := f.profile("").Status()
	if len(st.Problems) != 2 || !strings.HasPrefix(st.Problems[0], "container: ") || !strings.HasPrefix(st.Problems[1], "config: ") {
		t.Errorf("problems %q", st.Problems)
	}
}

func TestStatusImageErrorsAreAProblem(t *testing.T) {
	f := newFixture(t, "packages:\n  a: {script: s, needs: [ghost]}\n")
	if st := f.profile("").Status(); st.Image != build.ImageUnknown || len(st.Problems) != 1 || !strings.HasPrefix(st.Problems[0], "image: ") {
		t.Errorf("status %+v", st)
	}
}

func TestBuildMakesTheImageCurrentForEveryProfile(t *testing.T) {
	f := newFixture(t, "packages:\n  a: {script: sa}\n")
	work := f.newProfile("work", "packages:\n  w: {script: sw}\n")
	if err := f.tau.Build(false, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if st := work.Status(); st.Image != build.ImageCurrent {
		t.Errorf("image %v", st.Image)
	}
	write(t, filepath.Join(work.Dir, "config.yaml"), "packages:\n  w: {script: other}\n")
	if st := f.profile("").Status(); st.Image != build.ImageStale {
		t.Errorf("a change in another profile left the image %v", st.Image)
	}
}

func TestBuildRefusesDriftInAnyProfileAndNamesIt(t *testing.T) {
	f := newFixture(t, "packages:\n  a: {script: sa}\n")
	work := f.newProfile("work", "packages:\n  w: {script: sw}\n")
	write(t, filepath.Join(work.Dir, "config.runtime.yaml"), "packages:\n  w: {script: sw}\n  x: {script: sx}\n")
	err := f.tau.Build(false, &strings.Builder{})
	var drift *DriftError
	if !errors.As(err, &drift) || drift.Profile != "work" || !strings.Contains(err.Error(), "in profile work (x)") {
		t.Errorf("got %v", err)
	}
	if f.docker.State.ImageLabel != "" {
		t.Error("built anyway")
	}
}

func TestABrokenConfigInAnotherProfileNamesIt(t *testing.T) {
	f := newFixture(t, "")
	f.newProfile("work", "packages: [nope]\n")
	if err := f.tau.Build(false, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), `profile "work"`) {
		t.Errorf("got %v", err)
	}
}

func TestAnUnknownProfileIsAnError(t *testing.T) {
	f := newFixture(t, "")
	if _, err := f.tau.Profile("nope"); err == nil || !strings.Contains(err.Error(), `no profile "nope"`) {
		t.Errorf("got %v", err)
	}
}

func TestSessionsAndPreviewsCoverEveryProfile(t *testing.T) {
	f := newFixture(t, "")
	f.newProfile("work", "")
	f.docker.Start()
	f.docker.AddSession("pi", "main")
	f.docker.AddSession("p-work", "main")
	infos, err := f.tau.Sessions()
	if err != nil || len(infos) != 2 || infos[0].Profile != "default" || infos[1].Profile != "work" {
		t.Fatalf("got %+v %v", infos, err)
	}
	snap, screens, err := f.tau.Snapshot(5)
	if err != nil || len(snap) != 2 || snap[1].Profile != "work" || len(screens) != 2 || screens["work/main"][0] != "screen of main" {
		t.Errorf("got %+v %q %v", snap, screens, err)
	}
}

func TestStartWhenRunningDoesNothing(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	if got, err := f.tau.Start(); err != nil || got != container.AlreadyRunning || slices.Contains(f.docker.Did(), "run") {
		t.Errorf("outcome %q %v calls %v", got, err, f.docker.Did())
	}
}

func TestRestartIsANoopWhenNotRunning(t *testing.T) {
	f := newFixture(t, "")
	if got, err := f.tau.Restart(); err != nil || got != container.NotRunning || len(f.docker.Calls) != 1 {
		t.Errorf("outcome %q %v calls %v", got, err, f.docker.Did())
	}
}

func TestStartMountsEachProfilesSkillsAndPrintsWarnings(t *testing.T) {
	f := newFixture(t, "skills:\n  active: [voice, ghost]\n")
	voice := f.skill("voice")
	f.newProfile("work", "skills:\n  active: [voice]\n")
	if got, err := f.tau.Start(); err != nil || got != container.Started {
		t.Fatalf("outcome %q %v", got, err)
	}
	run := f.runArgs()
	if !has(run, "-v", voice+":/home/pi/.pi/agent/skills/voice") || !has(run, "-v", voice+":/home/p-work/.pi/agent/skills/voice") {
		t.Errorf("skills not mounted: %v", run)
	}
	if !strings.Contains(f.stderr.String(), "active skill not found, skipping: ghost") {
		t.Errorf("warning lost: %q", f.stderr)
	}
}

func TestAProfileCreatedAfterOpenIsInTheNextStart(t *testing.T) {
	f := newFixture(t, "")
	f.tau.Profile("")
	work := f.newProfile("late", "")
	if _, err := f.tau.Start(); err != nil {
		t.Fatal(err)
	}
	if !has(f.runArgs(), "-v", work.PiDir()+":/home/p-late/.pi") {
		t.Errorf("run %v", f.runArgs())
	}
	if st, err := os.Stat(work.PiDir()); err != nil || !st.IsDir() {
		t.Error("the new profile's directories were not prepared")
	}
}

func TestABrokenConfigStopsARestartBeforeTheContainerIsTouched(t *testing.T) {
	for name, cfg := range map[string]string{
		"skills":     "skills: [nope]\n",
		"workspaces": "workspaces: {mode: nope}\n",
		"rules":      "rules: [nope]\n",
	} {
		f := newFixture(t, cfg)
		f.docker.Start()
		if _, err := f.tau.Restart(); err == nil {
			t.Errorf("%s: restarted with a broken config", name)
		}
		if did := f.docker.Did(); len(did) != 1 {
			t.Errorf("%s: the container was touched: %v", name, did)
		}
	}
}

func TestABrokenSkillsConfigNamesTheProfile(t *testing.T) {
	f := newFixture(t, "")
	f.newProfile("work", "skills: [nope]\n")
	if _, err := f.tau.Start(); err == nil || !strings.Contains(err.Error(), "skills (work)") {
		t.Errorf("got %v", err)
	}
}

func TestTheRulesAreMountedFromTheDefaultProfile(t *testing.T) {
	f := newFixture(t, "rules: ~/rules\n")
	rules := filepath.Join(f.home, "rules")
	os.MkdirAll(rules, 0o755)
	if _, err := f.tau.Start(); err != nil {
		t.Fatal(err)
	}
	if !has(f.runArgs(), "-v", rules+":"+container.RulesDir+":ro") {
		t.Errorf("rules not mounted: %v", f.runArgs())
	}
}

func TestAFailedProxyStartIsReportedButTheContainerStays(t *testing.T) {
	f := newFixture(t, "proxies:\n  defs:\n    gh: {system_binary: /usr/bin/gh, agent_command: gh, env_from: exit 3}\n  active: [gh]\n")
	got, err := f.tau.Start()
	if err == nil || !strings.Contains(err.Error(), "env_from") || !strings.Contains(err.Error(), "tau proxies reload") {
		t.Fatalf("got %v", err)
	}
	if got != "" || !f.docker.State.Running {
		t.Errorf("outcome %q running %v", got, f.docker.State.Running)
	}
}

func TestASharedProfileWorksInTheDefaultProfilesWorkspace(t *testing.T) {
	f := newFixture(t, "")
	work := f.newProfile("work", "workspaces: {mode: shared}\n")
	if work.Workspaces.Root != f.profile("").Workspace() || work.Sessions.Workspace != "/workspace" {
		t.Errorf("root %s, sessions start in %s", work.Workspaces.Root, work.Sessions.Workspace)
	}
	play := f.newProfile("play", "")
	if play.Workspaces.Root != play.Workspace() || play.Sessions.Workspace != "/srv/profiles/play/workspace" {
		t.Errorf("root %s, sessions start in %s", play.Workspaces.Root, play.Sessions.Workspace)
	}
}
