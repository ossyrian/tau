package cmd

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/tau"
)

// skill makes a skill directory in the default search path and returns it.
func (h *harness) skill(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(h.env["HOME"], ".agents", "skills", name)
	write(t, filepath.Join(dir, "SKILL.md"), "# "+name)
	return dir
}

func TestStatusReportsEachFact(t *testing.T) {
	h := newHarness(t, goodBase+"skills:\n  active: [voice]\n", "packages:\n  x: {script: echo x}\n")
	h.skill(t, "voice")
	if code := h.app.Run([]string{"build", "--ignore-drift"}); code != 0 {
		t.Fatal(h.err)
	}
	h.docker.Start()
	if code := h.app.Run([]string{"status"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	row := rowOf(t, h.out.String(), "default")
	assertHasWords(t, row, "running", "current")
	if !strings.Contains(strings.Join(row, " "), "need a decision") || !strings.Contains(strings.Join(row, " "), "pending restart") {
		t.Errorf("drift and pending skills not reported: %q", row)
	}
}

func TestStatusSaysWhetherTheContainerIsRunningStoppedOrMissing(t *testing.T) {
	for want, setup := range map[string]func(h *harness){
		"not":     func(*harness) {},
		"stopped": func(h *harness) { h.docker.State.Exists = true },
		"running": func(h *harness) { h.docker.Start() },
	} {
		h := newHarness(t, goodBase, "")
		setup(h)
		h.app.Run([]string{"status"})
		assertHasWords(t, rowOf(t, h.out.String(), "default"), want)
	}
}

func TestStatusProblemsGoToStderrAndFailTheCommand(t *testing.T) {
	h := newHarness(t, "packages: [bad", "")
	if code := h.app.Run([]string{"status"}); code != 1 || !strings.Contains(h.err.String(), "config") {
		t.Errorf("exit %d err %q", code, h.err)
	}
	if h.out.Len() == 0 {
		t.Error("the rest of the status was not printed")
	}
}

func TestSkillsListShowsNameStateAndPath(t *testing.T) {
	h := newHarness(t, "skills:\n  active: [foo]\n", "")
	foo, barbaz := h.skill(t, "foo"), h.skill(t, "barbaz")
	h.docker.Start()
	h.docker.State.Mounts["/home/pi/.pi/agent/skills/foo"] = foo
	if code := h.app.Run([]string{"skills", "list"}); code != 0 {
		t.Fatal(h.err)
	}
	assertHasWords(t, rowOf(t, h.out.String(), "foo"), "synced", foo)
	assertHasWords(t, rowOf(t, h.out.String(), "barbaz"), "inactive", barbaz)
}

func TestSkillsActivateAndDeactivate(t *testing.T) {
	h := newHarness(t, goodBase, "")
	h.skill(t, "voice")
	h.app.Run([]string{"skills", "activate", "voice"})
	if got, _ := config.LoadSkills(h.home); !reflect.DeepEqual(got.Active, []string{"voice"}) {
		t.Errorf("active %v", got.Active)
	}
	h.app.Run([]string{"skills", "deactivate", "voice"})
	if h.out.String() != "voice\nvoice\n" {
		t.Errorf("out %q", h.out)
	}
	if got, _ := config.LoadSkills(h.home); len(got.Active) != 0 {
		t.Errorf("active %v", got.Active)
	}
}

func TestSkillsPaths(t *testing.T) {
	h := newHarness(t, "skills:\n  paths: [~/.agents/skills, /gone]\n", "")
	h.skill(t, "a")
	h.skill(t, "b")
	if code := h.app.Run([]string{"skills", "paths", "list"}); code != 0 {
		t.Fatal(h.err)
	}
	assertHasWords(t, rowOf(t, h.out.String(), "~/.agents/skills"), "found", "2")
	assertHasWords(t, rowOf(t, h.out.String(), "/gone"), "missing", "0")
	h.out.Reset()
	extra := realDir(t)
	h.app.Run([]string{"skills", "paths", "add", extra})
	h.app.Run([]string{"skills", "paths", "rm", "/gone"})
	got, _ := config.LoadSkills(h.home)
	if h.out.String() != extra+"\n/gone\n" || !reflect.DeepEqual(got.Paths, []string{"~/.agents/skills", extra}) {
		t.Errorf("out %q paths %v", h.out, got.Paths)
	}
}

func TestSkillsErrorsAndUsage(t *testing.T) {
	h := newHarness(t, "skills: [broken]\n", "")
	for _, args := range [][]string{
		{"skills", "list"}, {"skills", "activate", "x"}, {"skills", "deactivate", "x"},
		{"skills", "paths", "list"}, {"skills", "paths", "add", "/x"}, {"skills", "paths", "rm", "/x"},
	} {
		if code := h.app.Run(args); code != 1 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	for _, args := range [][]string{
		{"skills", "bogus"}, {"skills", "list", "x"},
		{"skills", "activate"}, {"skills", "activate", "a", "b"}, {"skills", "deactivate"},
		{"skills", "paths", "add"}, {"skills", "paths", "rm"}, {"skills", "paths", "add", "a", "b"},
		{"skills", "paths", "bogus"}, {"skills", "add", "/x"}, {"skills", "remove", "x"},
	} {
		if code := h.app.Run(args); code != 1 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func TestEnvCommands(t *testing.T) {
	h := newHarness(t, goodBase, "")
	for _, args := range [][]string{{"env", "set", "TOKEN", "abcdefgh1234"}, {"env", "set", "PLAIN=hello"}, {"env", "set", "EQ=a=b"}} {
		if code := h.app.Run(args); code != 0 {
			t.Fatalf("%v: %s", args, h.err)
		}
	}
	h.out.Reset()
	h.app.Run([]string{"env", "list"})
	assertHasWords(t, rowOf(t, h.out.String(), "TOKEN"), "••••••••1234")
	if strings.Contains(h.out.String(), "hello") || strings.Contains(h.out.String(), "abcdefgh") {
		t.Errorf("list shows a secret:\n%s", h.out)
	}
	h.out.Reset()
	h.app.Run([]string{"env", "list", "--show"})
	assertHasWords(t, rowOf(t, h.out.String(), "TOKEN"), "abcdefgh1234")
	assertHasWords(t, rowOf(t, h.out.String(), "PLAIN"), "hello")
	assertHasWords(t, rowOf(t, h.out.String(), "EQ"), "a=b")
	h.out.Reset()
	if code := h.app.Run([]string{"env", "unset", "PLAIN"}); code != 0 || h.out.String() != "PLAIN\n" {
		t.Errorf("exit %d out %q", code, h.out)
	}
	if code := h.app.Run([]string{"env", "unset", "PLAIN"}); code != 1 || !strings.Contains(h.err.String(), "PLAIN") {
		t.Errorf("unset twice: exit %d err %q", code, h.err)
	}
}

func TestEnvNeverEchoesSecretsOnSet(t *testing.T) {
	h := newHarness(t, goodBase, "")
	h.app.Run([]string{"env", "set", "SECRET", "supersecretvalue"})
	if strings.Contains(h.out.String()+h.err.String(), "supersecretvalue") {
		t.Errorf("secret echoed: %q %q", h.out, h.err)
	}
	if h.out.String() != "SECRET\n" {
		t.Errorf("out %q", h.out)
	}
}

func TestEnvUsageAndErrors(t *testing.T) {
	h := newHarness(t, goodBase, "")
	for _, args := range [][]string{{"env", "bogus"}, {"env", "set"}, {"env", "set", "A"}, {"env", "set", "A", "b", "c"}, {"env", "unset"}, {"env", "list", "x"}} {
		if code := h.app.Run(args); code != 1 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if code := h.app.Run([]string{"env", "set", "1BAD", "x"}); code != 1 {
		t.Errorf("bad name: exit %d", code)
	}
}

func TestInteractiveFlagStartsTheTUIOnTheSelectedProfile(t *testing.T) {
	for _, flag := range []string{"-i", "--interactive"} {
		h := newHarness(t, goodBase, "")
		var got *tau.Profile
		h.app.TUI = func(p *tau.Profile) error { got = p; return nil }
		if code := h.app.Run([]string{flag}); code != 0 || got == nil || got.Name != "default" {
			t.Errorf("%s: exit %d profile %v", flag, code, got)
		}
	}
}

func TestInteractiveNeedsATerminal(t *testing.T) {
	h := newHarness(t, goodBase, "")
	h.app.TUI = func(*tau.Profile) error { t.Error("ran without a terminal"); return nil }
	h.app.Interactive = false
	if code := h.app.Run([]string{"-i"}); code != 1 || !strings.Contains(h.err.String(), "terminal") {
		t.Errorf("exit %d err %q", code, h.err)
	}
	h.app.Interactive = true
	h.app.TUI = func(*tau.Profile) error { return errors.New("render broke") }
	if code := h.app.Run([]string{"-i"}); code != 1 || !strings.Contains(h.err.String(), "render broke") {
		t.Errorf("exit %d err %q", code, h.err)
	}
	if code := h.app.Run([]string{"-i", "extra"}); code != 1 {
		t.Errorf("extra arg: exit %d", code)
	}
}

func TestEnvSetWarnsOnACredentialNameOnly(t *testing.T) {
	h := newHarness(t, goodBase, "")
	h.app.Run([]string{"env", "set", "API_TOKEN", "x"})
	if !strings.Contains(h.err.String(), "tau proxies env set") {
		t.Errorf("no warning: %q", h.err)
	}
	h.err.Reset()
	h.app.Run([]string{"env", "set", "EDITOR", "vim"})
	if h.err.Len() != 0 {
		t.Errorf("warned about a plain name: %q", h.err)
	}
}
