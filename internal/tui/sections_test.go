package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/config"
)

// open puts the named section on screen.
func open(t *testing.T, m *Root, name string) {
	t.Helper()
	for i, s := range m.sections {
		if s.Name() == name {
			drive(t, m, key(string(rune('1'+i))))
			return
		}
	}
	t.Fatalf("no section %q", name)
}

// A table pane is exactly what bubbles/table draws, so its rows appear on
// screen as words; these tests look for words, never for spacing.
func onScreen(m *Root, words ...string) []string {
	var missing []string
	s := screen(m)
	for _, w := range words {
		if !strings.Contains(s, w) {
			missing = append(missing, w)
		}
	}
	return missing
}

func TestEveryListedSectionShowsTheProfileItsRowsBelongTo(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "proxies:\n  defs:\n    aws: {system_binary: /x, agent_command: aws}\n", "")
	work := f.profile("work")
	writeFile(t, filepath.Join(work.Dir, "config.yaml"), "packages:\n  p: {script: s}\n")
	writeFile(t, work.EnvFile(), "K=v\n")
	os.MkdirAll(filepath.Join(work.Workspace(), "w"), 0o755)
	f.addSkill("s", "# s")
	f.addSession("work", "main")
	m := newRootOn(t, work)
	for _, name := range []string{"sessions", "skills", "packages", "env", "proxies", "workspaces"} {
		open(t, m, name)
		if miss := onScreen(m, "PROFILE", "work"); len(miss) > 0 {
			t.Errorf("%s: missing %v", name, miss)
		}
	}
}

func TestSessionsAreSearchableByNameAndByProfile(t *testing.T) {
	f := newFixture(t)
	f.addSession("", "alpha")
	f.addSession("work", "beta")
	m := newRoot(t, f)
	open(t, m, "sessions")
	send(t, m, "/", "w", "o", "r", "k", "enter")
	if miss := onScreen(m, "beta"); len(miss) > 0 || strings.Contains(screen(m), "alpha") {
		t.Errorf("filter by profile: %q", screen(m))
	}
}

func TestPackagesAreSearchableByInstallMethod(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "packages:\n  pg: {apt: [postgresql]}\n  tool: {script: echo hi}\n", "")
	m := newRoot(t, f)
	open(t, m, "packages")
	send(t, m, "/", "a", "p", "t", "enter")
	s := screen(m)
	if !strings.Contains(s, "pg") || strings.Contains(s, "tool") {
		t.Errorf("filter by install method:\n%s", s)
	}
}

func TestProxiesAreSearchableByTheCommandTheAgentTypes(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "proxies:\n  defs:\n    prod-readonly: {system_binary: /usr/bin/x, agent_command: aws}\n    slack: {system_binary: /usr/bin/y, agent_command: slack}\n", "")
	m := newRoot(t, f)
	open(t, m, "proxies")
	send(t, m, "/", "a", "w", "s", "enter")
	s := screen(m)
	if !strings.Contains(s, "prod-readonly") || strings.Contains(s, "slack") {
		t.Errorf("filter by command:\n%s", s)
	}
}

func TestEnvSearchCoversEveryColumnIncludingAMaskedValue(t *testing.T) {
	f := newFixture(t)
	f.setVars("ALPHA=zebra-value", "BETA=other")
	m := newRoot(t, f)
	open(t, m, "env")
	send(t, m, "/", "z", "e", "b", "r", "a", "enter")
	s := screen(m)
	if !strings.Contains(s, "ALPHA") || strings.Contains(s, "BETA") {
		t.Errorf("search by value:\n%s", s)
	}
	if strings.Contains(s, "zebra-value") {
		t.Error("a search revealed a masked value")
	}
}

func TestEmptyEnvSaysHowToAddAVariableAsTheOtherSectionsDo(t *testing.T) {
	m := newRoot(t, newFixture(t))
	open(t, m, "env")
	if !strings.Contains(screen(m), "no variables. Press n to add one.") {
		t.Errorf("no hint:\n%s", screen(m))
	}
	send(t, m, "n")
	if !m.sections[m.active].Capturing() {
		t.Error("n did not start a new variable")
	}
}

func TestSkillsShowTheSelectedSkillsMarkdownInAScrollableViewport(t *testing.T) {
	f := newFixture(t)
	f.addSkill("big", "# Title\n"+strings.Repeat("line of text\n", 80)+"THE-END\n")
	m := newRoot(t, f)
	open(t, m, "skills")
	if miss := onScreen(m, "Title"); len(miss) > 0 {
		t.Fatalf("SKILL.md not shown: %q", screen(m))
	}
	if strings.Contains(screen(m), "THE-END") {
		t.Fatal("the whole file is shown; there is nothing to scroll")
	}
	send(t, m, "tab", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown")
	if !strings.Contains(screen(m), "THE-END") {
		t.Errorf("paging down did not reach the end:\n%s", screen(m))
	}
	if !strings.Contains(m.View().Content, "\x1b[") {
		t.Error("Markdown is not highlighted")
	}
}

func TestSkillsHighlightingStaysInTheTerminalPalette(t *testing.T) {
	f := newFixture(t)
	f.addSkill("s", "---\nname: s\n---\n# Head\n`code` **bold** *em*\n")
	m := newRoot(t, f)
	open(t, m, "skills")
	themed(t, "skills screen", m.View().Content)
}

func TestSkillsSpaceTogglesAndPathsCanBeReachedWithP(t *testing.T) {
	f := newFixture(t)
	f.addSkill("voice", "# voice")
	writeFile(t, filepath.Join(f.userHome, "some", "dir", "x", "SKILL.md"), "# x")
	writeConfig(t, f, "skills:\n  paths: [~/.agents/skills, ~/some/dir]\n", "")
	m := newRoot(t, f)
	open(t, m, "skills")
	send(t, m, "space")
	if got := f.activeSkills(); !slices.Equal(got, []string{"voice"}) {
		t.Errorf("active %v", got)
	}
	send(t, m, "p")
	if miss := onScreen(m, "~/some/dir"); len(miss) > 0 {
		t.Errorf("paths not shown: %q", screen(m))
	}
}

func TestSkillsXTogglesLikeSpace(t *testing.T) {
	f := newFixture(t)
	f.addSkill("voice", "# voice")
	m := newRoot(t, f)
	open(t, m, "skills")
	send(t, m, "x")
	if got := f.activeSkills(); !slices.Equal(got, []string{"voice"}) {
		t.Errorf("active %v", got)
	}
}

func TestSkillsEOpensSKILLmdInTheEditor(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "myeditor --wait")
	f := newFixture(t)
	dir := f.addSkill("voice", "# voice")
	m := newRoot(t, f)
	open(t, m, "skills")
	_, cmd := m.Update(key("e"))
	msg, ok := runCmd(cmd).(execMsg)
	if !ok {
		t.Fatalf("e did not hand the terminal over: %T", msg)
	}
	if want := []string{"myeditor", "--wait", dir + "/SKILL.md"}; !reflect.DeepEqual(msg.cmd.Args, want) {
		t.Errorf("args %v want %v", msg.cmd.Args, want)
	}
}

func TestSkillsEWithoutAPathSaysSo(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "skills:\n  active: [gone]\n", "")
	m := newRoot(t, f)
	open(t, m, "skills")
	_, cmd := m.Update(key("e"))
	if d, ok := runCmd(cmd).(doneMsg); !ok || d.err == nil {
		t.Errorf("want an error notice, got %v", d)
	}
}

func TestEditorPrefersVisualThenEditorThenVi(t *testing.T) {
	t.Setenv("VISUAL", "code -w")
	t.Setenv("EDITOR", "nano")
	if c, _ := editorCmd("/f"); !reflect.DeepEqual(c.Args, []string{"code", "-w", "/f"}) {
		t.Errorf("visual: %v", c.Args)
	}
	t.Setenv("VISUAL", "")
	if c, _ := editorCmd("/f"); !reflect.DeepEqual(c.Args, []string{"nano", "/f"}) {
		t.Errorf("editor: %v", c.Args)
	}
	t.Setenv("EDITOR", "")
	if c, err := editorCmd("/f"); err == nil && c.Args[0] != "vi" {
		t.Errorf("fallback: %v", c.Args)
	}
}

func TestPackagesShowTheSelectedPackagesYAML(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "packages:\n  pg: {apt: [postgresql]}\n", "")
	m := newRoot(t, f)
	open(t, m, "packages")
	if miss := onScreen(m, "postgresql"); len(miss) > 0 {
		t.Errorf("YAML not shown:\n%s", screen(m))
	}
}

func TestPackagesAcceptAndRejectDriftOnTheSelectedRow(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	m := newRoot(t, f)
	open(t, m, "packages")
	if miss := onScreen(m, "added at runtime"); len(miss) > 0 {
		t.Fatalf("drift not shown:\n%s", screen(m))
	}
	send(t, m, "down", "a")
	base, _ := os.ReadFile(filepath.Join(f.home, "config.yaml"))
	if !strings.Contains(string(base), "r:") {
		t.Errorf("accept did not add r to config.yaml:\n%s", base)
	}
}

func TestPackagesRefuseABuildWhileThereIsDrift(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "packages:\n  a: {script: sa}\n", "packages:\n  a: {script: sa}\n  r: {script: sr}\n")
	m := newRoot(t, f)
	open(t, m, "packages")
	send(t, m, "b")
	if f.ran("build") {
		t.Errorf("built with drift: %v", f.docker.Did())
	}
}

func TestPackagesBuildShowsItsLogInTheDetailPane(t *testing.T) {
	f := newFixture(t)
	f.docker.BuildLog = "Step 1/3 : FROM debian\nSuccessfully built\n"
	m := newRoot(t, f)
	open(t, m, "packages")
	send(t, m, "b")
	if !f.ran("build") || !strings.Contains(screen(m), "Successfully built") {
		t.Errorf("calls %v\n%s", f.docker.Did(), screen(m))
	}
}

func TestProxiesShowTheDefinitionAndToggleUse(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "proxies:\n  packages:\n    aws-cli: {script: install}\n  defs:\n    aws: {package: aws-cli, binary: bin/aws, agent_command: aws, deny: [--debug]}\n  active: [aws]\n", "")
	m := newRoot(t, f)
	open(t, m, "proxies")
	if miss := onScreen(m, "agent_command", "--debug"); len(miss) > 0 {
		t.Errorf("definition missing %v:\n%s", miss, screen(m))
	}
	send(t, m, "t")
	if got := f.activeProxies(); len(got) != 0 {
		t.Errorf("t: active %v", got)
	}
	send(t, m, "space")
	if got := f.activeProxies(); !slices.Equal(got, []string{"aws"}) {
		t.Errorf("space: active %v", got)
	}
}

func TestEnterOpensAProxysVariablesAndEscReturns(t *testing.T) {
	f := newFixture(t)
	writeConfig(t, f, "proxies:\n  defs:\n    aws: {system_binary: /x, agent_command: aws}\n", "")
	writeFile(t, filepath.Join(f.home, "secrets", "aws.env"), "AWS_REGION=eu-west-1\n")
	m := newRoot(t, f)
	open(t, m, "proxies")
	send(t, m, "enter")
	if miss := onScreen(m, "AWS_REGION"); len(miss) > 0 {
		t.Fatalf("variables not shown:\n%s", screen(m))
	}
	send(t, m, "esc")
	if miss := onScreen(m, "agent_command"); len(miss) > 0 {
		t.Errorf("did not return to the proxies:\n%s", screen(m))
	}
}

func TestWorkspacesListFilesOfTheSelectedEntry(t *testing.T) {
	f := newFixture(t)
	host := t.TempDir()
	os.MkdirAll(filepath.Join(host, "cmd"), 0o755)
	os.WriteFile(filepath.Join(host, "main.go"), []byte("x"), 0o644)
	writeConfig(t, f, "workspaces:\n  live:\n    proj: "+host+"\n", "")
	m := newRoot(t, f)
	open(t, m, "workspaces")
	if miss := onScreen(m, "proj", "live", "main.go", "cmd/"); len(miss) > 0 {
		t.Errorf("missing %v:\n%s", miss, screen(m))
	}
}

func TestWorkspacesAddAsksForADirectoryThenAName(t *testing.T) {
	f := newFixture(t)
	m := newRoot(t, f)
	open(t, m, "workspaces")
	app, live := filepath.Join(f.userHome, "src", "app"), filepath.Join(f.userHome, "src", "live")
	writeFile(t, filepath.Join(app, "main.go"), "x")
	os.MkdirAll(live, 0o755)
	send(t, m, "a")
	for _, r := range app {
		send(t, m, string(r))
	}
	send(t, m, "enter", "enter")
	if _, err := os.Stat(filepath.Join(f.prof.Workspace(), "app", "main.go")); err != nil {
		t.Errorf("no copy: %v", err)
	}
	send(t, m, "A")
	for _, r := range live {
		send(t, m, string(r))
	}
	send(t, m, "enter", "enter")
	if w, _ := config.LoadWorkspaces(f.home); w.Live["live"] != live {
		t.Errorf("live %v", w.Live)
	}
}

func TestWorkspacesRemoveConfirmsFirst(t *testing.T) {
	f := newFixture(t)
	proj := filepath.Join(f.prof.Workspace(), "proj")
	os.MkdirAll(proj, 0o755)
	m := newRoot(t, f)
	open(t, m, "workspaces")
	send(t, m, "d", "n")
	if _, err := os.Stat(proj); err != nil {
		t.Fatal("removed without confirming")
	}
	send(t, m, "d", "y")
	if _, err := os.Stat(proj); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
}

func TestEnvStillMasksRevealsAndEdits(t *testing.T) {
	f := newFixture(t)
	f.setVars("TOKEN=abcdefgh1234")
	m := newRoot(t, f)
	open(t, m, "env")
	if strings.Contains(screen(m), "abcdefgh") {
		t.Fatal("secret shown before reveal")
	}
	send(t, m, "v")
	if !strings.Contains(screen(m), "abcdefgh1234") {
		t.Error("v did not reveal")
	}
	send(t, m, "e", "x", "enter")
	if got := f.vars(); len(got) != 1 || got[0].Value != "x" {
		t.Errorf("vars %v", got)
	}
}

func TestHomeOffersStartStopRestart(t *testing.T) {
	f := newFixture(t)
	f.docker.State.Running = false
	m := newRoot(t, f)
	send(t, m, "l", "s") // the menu has the focus at first; l opens the section
	if !f.ran("run") || !f.docker.State.Running {
		t.Errorf("calls %v", f.docker.Did())
	}
}

// A warning written while the interface owns the terminal would land in the
// middle of its frame and tear it, so it goes to the bottom line instead.
func TestWarningsShowOnTheBottomLineAndNeverReachTheTerminal(t *testing.T) {
	f := newFixture(t)
	var terminal strings.Builder
	f.tau.SetStderr(&terminal)
	writeConfig(t, f, "skills:\n  active: [gone]\n", "")
	f.docker.State.Running = false
	m := newRoot(t, f)
	send(t, m, "l", "s")
	if !f.docker.State.Running {
		t.Fatalf("not started: %v", f.docker.Did())
	}
	if out := screen(m); !strings.Contains(out, "started") || !strings.Contains(out, "active skill not found, skipping: gone") {
		t.Errorf("the bottom line lacks the outcome or the warning:\n%s", out)
	}
	if terminal.Len() != 0 {
		t.Errorf("written to the terminal: %q", terminal.String())
	}
}

func TestAWarningOutsideAJobShowsAtOnce(t *testing.T) {
	m := newRoot(t, newFixture(t))
	fmt.Fprintln(m.warnings, "tau: rules directory not found, skipping: /x")
	drive(t, m, statusMsg{})
	if out := screen(m); !strings.Contains(out, "rules directory not found, skipping: /x") || strings.Contains(out, "tau:") {
		t.Errorf("warning not shown as a notice:\n%s", out)
	}
}

func TestAJobWithNoNoticeShowsOnlyItsWarnings(t *testing.T) {
	m := newRoot(t, newFixture(t))
	m.busy = "working"
	fmt.Fprintln(m.warnings, "tau: skipped x")
	drive(t, m, doneMsg{})
	if m.notice != "skipped x" || m.noticeKind != noticeWarn {
		t.Errorf("notice %q kind %d", m.notice, m.noticeKind)
	}
}

func TestAttachingCarriesTheProfilesClipboard(t *testing.T) {
	f := newFixture(t)
	f.addSession("work", "main")
	m := newRoot(t, f)
	open(t, m, "sessions")
	m.View()
	_, cmd := m.Update(key("enter"))
	msg, ok := runCmd(cmd).(execMsg)
	if !ok {
		t.Fatalf("enter did not hand the terminal over: %T", msg)
	}
	if msg.clip != f.profile("work").Sessions.Clip || msg.clip == f.prof.Sessions.Clip {
		t.Errorf("clip %v, want the work profile's", msg.clip)
	}
}
