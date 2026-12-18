package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/e2e.golden")

var binDir string

func TestMain(m *testing.M) {
	flag.Parse()
	dir, err := os.MkdirTemp("", "tau-e2e-bin-")
	if err != nil {
		panic(err)
	}
	binDir = dir
	coverDir := os.Getenv("TAU_E2E_COVERDIR")
	for out, pkg := range map[string]string{"tau": ".", "docker": "./testdata/fakedocker"} {
		args := []string{"build", "-o", filepath.Join(dir, out)}
		if coverDir != "" && out == "tau" {
			args = append(args, "-cover", "-coverpkg=github.com/ossyrian/tau/...")
		}
		build := exec.Command("go", append(args, pkg)...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

const configYAML = `# hand-written config
rules: ~/rules
packages:
  jq:
    apt: [jq]
  tool:
    needs: [jq]
    check: command -v tool
    script: |
      echo install tool
    vars:
      version: "1.2"
    env:
      TOOL_HOME: /opt/tool
  mine:
    as: user
    script: echo mine
skills:
  paths: [~/.agents/skills]
  active: [voice]
proxies:
  packages:
    gh-cli:
      script: echo gh
      check: test -x "$PREFIX/bin/gh"
  defs:
    gh:
      package: gh-cli
      binary: bin/gh
      agent_command: gh
      description: GitHub CLI
      deny: [auth token]
    git:
      system_binary: /usr/bin/git
      agent_command: git
      runs_in: agent_directory
      env_from: printf 'export GIT_TOKEN=minted\n'
  active: [gh]
`

const runtimeYAML = `packages:
  jq:
    apt: [jq]
  tool:
    needs: [jq]
    check: command -v tool
    script: |
      echo install tool
    vars:
      version: "1.2"
    env:
      TOOL_HOME: /opt/tool
  mine:
    as: user
    script: echo mine changed
  extra:
    apt: [htop]
`

const dockerfile = "FROM scratch\n# @tau:packages\nCMD [\"pi\"]\n"

type fixture struct {
	root, home string
	env        []string
	log        string
	logAt      int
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

func run(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func newFixture(t *testing.T) *fixture {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	repo := filepath.Join(root, "repo")
	write(t, filepath.Join(home, ".tau", "config.yaml"), configYAML)
	write(t, filepath.Join(home, ".tau", "config.runtime.yaml"), runtimeYAML)
	write(t, filepath.Join(home, ".tau", "secrets", "gh.env"), "GH_HOST=github.com\n")
	write(t, filepath.Join(home, ".agents", "skills", "voice", "SKILL.md"), "# voice\n")
	write(t, filepath.Join(home, ".agents", "skills", "prune", "SKILL.md"), "# prune\n")
	write(t, filepath.Join(home, "more-skills", "extra", "SKILL.md"), "# extra\n")
	write(t, filepath.Join(home, "dev", "app", "main.go"), "package main\n")
	write(t, filepath.Join(home, "dev", "live", "notes.md"), "notes\n")
	write(t, filepath.Join(home, "rules", "ast-grep", "rule.yml"), "id: r\n")
	write(t, filepath.Join(repo, "Dockerfile"), dockerfile)
	write(t, filepath.Join(repo, "pi-config", "agent", "settings.json"), "{}\n")
	run(t, repo, "git", "init", "-q")
	run(t, repo, "git", "add", ".")
	log := filepath.Join(root, "docker.log")
	return &fixture{
		root: root, home: home, log: log,
		env: []string{
			"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
			"HOME=" + home,
			"TMPDIR=" + root,
			"TAU_REPO=" + repo,
			"FAKE_DOCKER_LOG=" + log,
			"FAKE_DOCKER_STATE=" + filepath.Join(root, "docker.json"),
			"GOCOVERDIR=" + os.Getenv("TAU_E2E_COVERDIR"),
		},
	}
}

// tau runs the binary and returns a transcript of what it did: its output, its
// exit code and the docker calls it made.
func (f *fixture) tau(t *testing.T, env []string, args ...string) string {
	t.Helper()
	c := exec.Command(filepath.Join(binDir, "tau"), args...)
	c.Env = slices.Concat(f.env, env)
	c.Dir = f.home
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	code := 0
	if err := c.Run(); err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = exitErr.ExitCode()
	}
	calls, _ := os.ReadFile(f.log)
	newCalls := calls[f.logAt:]
	f.logAt = len(calls)
	var b strings.Builder
	fmt.Fprintf(&b, "$ %s tau %s\n", strings.Join(env, " "), strings.Join(args, " "))
	fmt.Fprintf(&b, "--- stdout\n%s--- stderr\n%s--- exit %d\n", stdout.String(), stderr.String(), code)
	if len(newCalls) > 0 {
		fmt.Fprintf(&b, "--- docker\n%s", newCalls)
	}
	return b.String() + "\n"
}

// tree lists every file under dir with its mode and content.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			fmt.Fprintf(&b, "%s/ %v\n", rel, info.Mode().Perm())
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %v\n%s\n", rel, info.Mode().Perm(), data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

var script = []struct {
	env  []string
	args []string
}{
	{nil, []string{"--help"}},
	{nil, []string{"status"}},
	{nil, []string{"packages", "list"}},
	{nil, []string{"packages", "diff"}},
	{nil, []string{"packages", "diff", "--exit-code"}},
	{nil, []string{"packages", "resolve"}},
	{nil, []string{"build", "--print"}},
	{nil, []string{"build", "--print", "--ignore-drift"}},
	{nil, []string{"skills", "list"}},
	{nil, []string{"skills", "activate", "prune"}},
	{nil, []string{"skills", "deactivate", "voice"}},
	{nil, []string{"skills", "activate", "nope"}},
	{nil, []string{"skills", "activate", "~/more-skills/extra"}},
	{nil, []string{"skills", "paths", "list"}},
	{nil, []string{"skills", "paths", "add", "~/more-skills"}},
	{nil, []string{"skills", "paths", "add", "~/more-skills"}},
	{nil, []string{"skills", "list"}},
	{nil, []string{"skills", "paths", "rm", "~/more-skills"}},
	{nil, []string{"env", "set", "FOO", "bar"}},
	{nil, []string{"env", "set", "API_TOKEN=abcdefgh"}},
	{nil, []string{"env", "set", "BAD"}},
	{nil, []string{"env", "list"}},
	{nil, []string{"env", "list", "--show"}},
	{nil, []string{"env", "unset", "FOO"}},
	{nil, []string{"env", "unset", "FOO"}},
	{nil, []string{"profiles", "list"}},
	{nil, []string{"profiles", "new", "work"}},
	{nil, []string{"profiles", "new", "work"}},
	{nil, []string{"profiles", "new", "Bad_Name"}},
	{nil, []string{"profiles", "workspaces", "work", "shared"}},
	{nil, []string{"profiles", "workspaces", "default", "shared"}},
	{nil, []string{"profiles", "list"}},
	{nil, []string{"workspaces", "add", "dev/app"}},
	{nil, []string{"workspaces", "add", "dev/app"}},
	{nil, []string{"workspaces", "add", "dev/app", "--name", "app2"}},
	{nil, []string{"workspaces", "add", "dev/live", "--live"}},
	{nil, []string{"workspaces", "add", "dev/live", "--live"}},
	{nil, []string{"workspaces", "list"}},
	{nil, []string{"workspaces", "cd", "app"}},
	{nil, []string{"workspaces", "cd", "live"}},
	{nil, []string{"workspaces", "cd"}},
	{nil, []string{"workspaces", "rm", "app2"}},
	{nil, []string{"workspaces", "rm", "nope"}},
	{nil, []string{"proxies", "list"}},
	{nil, []string{"proxies", "activate", "git"}},
	{nil, []string{"proxies", "activate", "git"}},
	{nil, []string{"proxies", "activate", "nope"}},
	{nil, []string{"proxies", "env", "set", "gh", "GH_TOKEN", "secret-value"}},
	{nil, []string{"proxies", "env", "list", "gh"}},
	{nil, []string{"proxies", "env", "list", "gh", "--show"}},
	{nil, []string{"proxies", "env", "unset", "gh", "GH_TOKEN"}},
	{nil, []string{"proxies", "env", "unset", "gh", "GH_TOKEN"}},
	{nil, []string{"new", "s1"}},
	{nil, []string{"list"}},
	{nil, []string{"start"}},
	{nil, []string{"start"}},
	{nil, []string{"status"}},
	{nil, []string{"skills", "list"}},
	{nil, []string{"-p", "work", "proxies", "activate", "gh"}},
	{nil, []string{"-p", "work", "proxies", "list"}},
	{[]string{"TAU_PROFILE=work"}, []string{"skills", "list"}},
	{nil, []string{"new", "s1"}},
	{nil, []string{"sessions", "new", "--name", "s2"}},
	{nil, []string{"new", "s1"}},
	{nil, []string{"new", "bad.name"}},
	{nil, []string{"-p", "work", "new", "w1"}},
	{nil, []string{"list"}},
	{nil, []string{"sessions", "list"}},
	{nil, []string{"attach", "s"}},
	{nil, []string{"attach", "w1"}},
	{nil, []string{"-p", "work", "attach", "w1"}},
	{nil, []string{"kill", "s2"}},
	{nil, []string{"shell"}},
	{nil, []string{"proxies", "reload"}},
	{nil, []string{"proxies", "refresh"}},
	{nil, []string{"proxies", "refresh", "git"}},
	{nil, []string{"proxies", "refresh", "nope"}},
	{nil, []string{"proxies", "deactivate", "git"}},
	{nil, []string{"restart"}},
	{nil, []string{"stop"}},
	{nil, []string{"stop"}},
	{nil, []string{"restart"}},
	{nil, []string{"build", "--ignore-drift"}},
	{nil, []string{"status"}},
	{nil, []string{"workspaces", "rm", "live"}},
	{nil, []string{"-p", "nope", "status"}},
	{nil, []string{"bogus"}},
	{nil, []string{"sessions"}},
	{nil, []string{"-i"}},
}

// tempName matches the random part of a temporary directory's name.
var tempName = regexp.MustCompile(`(tau-env-)[0-9]+`)

func TestCLITranscriptMatchesGolden(t *testing.T) {
	f := newFixture(t)
	var b strings.Builder
	for _, step := range script {
		b.WriteString(f.tau(t, step.env, step.args...))
	}
	b.WriteString("=== files under HOME\n")
	b.WriteString(tree(t, f.home))
	got := strings.ReplaceAll(b.String(), f.root, "$ROOT")
	got = tempName.ReplaceAllString(got, "${1}N")

	golden := filepath.Join("testdata", "e2e.golden")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		diffPath := filepath.Join(t.TempDir(), "got")
		os.WriteFile(diffPath, []byte(got), 0o644)
		out, _ := exec.Command("diff", "-u", golden, diffPath).CombinedOutput()
		t.Fatalf("transcript differs from %s:\n%s", golden, out)
	}
}
