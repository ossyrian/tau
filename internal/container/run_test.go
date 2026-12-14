package container

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/profile"
)

func prof(t *testing.T, root, name string) profile.Profile {
	t.Helper()
	p, err := profile.Set{Root: root}.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// baseSpec is a container with only the default profile, which owns the
// shared workspace.
func baseSpec(t *testing.T) Spec {
	t.Helper()
	h := t.TempDir()
	d := prof(t, h, "default")
	return Spec{
		Name: "tau", Image: "tau:latest", Ports: "8400-8409", Home: h,
		Profiles: []Member{{Profile: d, Workspace: d.Workspace(), WorkspaceDest: SharedWorkspace}},
	}
}

func has(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		if reflect.DeepEqual(args[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}

// shipping is a pi-config that ships files and has retired none.
func shipping(files ...string) func(string) (Shipped, error) {
	return func(string) (Shipped, error) { return Shipped{Files: files}, nil }
}

func TestRunArgsHoldNoCredentialsAndNoEnvFile(t *testing.T) {
	s := baseSpec(t)
	write(t, s.Profiles[0].Profile.EnvFile(), "SECRET=1\n")
	joined := strings.Join(RunArgs(s, &strings.Builder{}), " ")
	for _, bad := range []string{"--env-file", "--tmpfs", "AWS_", "SECRET", ".tau"} {
		if strings.Contains(joined, bad) {
			t.Errorf("%q in %s", bad, joined)
		}
	}
	// A setuid binary must not let one profile's user become another's.
	if !strings.Contains(joined, "--security-opt no-new-privileges") {
		t.Errorf("no-new-privileges missing: %s", joined)
	}
}

// The git proxy can enter only the workspace, so a pool elsewhere breaks git.
// A repo's treehouse.toml replaces the user config and its root, but not the
// environment.
func TestRunArgsKeepTreehousePoolsInsideTheRepo(t *testing.T) {
	if a := RunArgs(baseSpec(t), &strings.Builder{}); !has(a, "-e", "TREEHOUSE_ROOT=.") {
		t.Errorf("TREEHOUSE_ROOT=. missing: %v", a)
	}
}

func TestRunArgsMountEveryProfileUnderItsOwnHome(t *testing.T) {
	s := baseSpec(t)
	w := prof(t, s.Home, "work")
	s.Profiles = append(s.Profiles, Member{Profile: w, Workspace: w.Workspace(), WorkspaceDest: w.Home() + "/workspace"})
	a := RunArgs(s, &strings.Builder{})
	for _, seq := range [][]string{
		{"-v", w.PiDir() + ":/home/p-work/.pi"},
		{"-v", w.Scripts() + ":/home/p-work/scripts"},
		{"-v", w.Share() + ":/home/p-work/share"},
		{"-v", w.Treehouse() + ":/home/p-work/.treehouse"},
		{"-v", w.Workspace() + ":/home/p-work/workspace"},
		{"-v", w.Efforts() + ":/home/p-work/efforts"},
		{"-v", w.EffortState() + ":/home/p-work/.effort"},
	} {
		if !has(a, seq...) {
			t.Errorf("missing %v", seq)
		}
	}
	for i, v := range a {
		if strings.Contains(v, "p-work") && strings.Contains(v, "/home/pi") {
			t.Errorf("arg %d mixes profiles: %s", i, v)
		}
	}
}

func TestASharedProfileMountsNoWorkspaceOfItsOwn(t *testing.T) {
	s := baseSpec(t)
	w := prof(t, s.Home, "work")
	s.Profiles = append(s.Profiles, Member{Profile: w, WorkspaceDest: SharedWorkspace})
	a := RunArgs(s, &strings.Builder{})
	if has(a, "-v", w.Workspace()+":"+SharedWorkspace) {
		t.Error("the shared workspace was mounted twice")
	}
	shared := 0
	for _, v := range a {
		if strings.HasPrefix(v, w.Workspace()+":") {
			t.Errorf("own workspace mounted: %s", v)
		}
		if strings.HasPrefix(v, ":") {
			t.Errorf("a mount with no source: %s", v)
		}
		if strings.HasSuffix(v, ":"+SharedWorkspace) {
			shared++
		}
	}
	if shared != 1 {
		t.Errorf("the shared workspace is mounted %d times, want once (by the default profile)", shared)
	}
}

func TestRunArgsOptionalFilesOnlyWhenPresent(t *testing.T) {
	s := baseSpec(t)
	d := s.Profiles[0].Profile
	joined := strings.Join(RunArgs(s, &strings.Builder{}), " ")
	for _, bad := range []string{"/home/pi/.gitconfig:ro", "/home/pi/.config/tau/zshrc", "/home/pi/.vimrc"} {
		if strings.Contains(joined, bad) {
			t.Errorf("%s present without its file", bad)
		}
	}
	for _, f := range []string{d.GitConfig(), d.Zshrc(), d.Vimrc()} {
		write(t, f, "x")
	}
	a := RunArgs(s, &strings.Builder{})
	for _, seq := range [][]string{
		{"-v", d.GitConfig() + ":/home/pi/.gitconfig:ro"},
		{"-v", d.Zshrc() + ":/home/pi/.config/tau/zshrc"},
		{"-v", d.Vimrc() + ":/home/pi/.vimrc"},
	} {
		if !has(a, seq...) {
			t.Errorf("missing %v", seq)
		}
	}
}

// TestRunArgsMountReadOnlyOnlyWhatTheAgentMustNotChange: the git identity.
// The effort state is writable, so /effort in Pi can change it; the efforts
// extension's guard keeps the agent's tools away from it.
func TestRunArgsMountReadOnlyOnlyWhatTheAgentMustNotChange(t *testing.T) {
	s := baseSpec(t)
	p := s.Profiles[0].Profile
	write(t, p.GitConfig(), "x")
	write(t, p.Zshrc(), "x")
	var ro []string
	for _, v := range RunArgs(s, &strings.Builder{}) {
		if strings.HasSuffix(v, ":ro") {
			ro = append(ro, v)
		}
	}
	want := []string{p.GitConfig() + ":/home/pi/.gitconfig:ro"}
	if !slices.Equal(ro, want) {
		t.Errorf("read-only mounts %v, want %v", ro, want)
	}
}

func TestRunArgsLiveMountsComeAfterTheWorkspaceMount(t *testing.T) {
	// Docker applies mounts in order; the live bind must sit on top of /workspace.
	s := baseSpec(t)
	live := filepath.Join(s.Home, "proj")
	os.MkdirAll(live, 0o755)
	s.Profiles[0].Live = map[string]string{"proj": live}
	a := strings.Join(RunArgs(s, &strings.Builder{}), "\n")
	if strings.Index(a, s.Profiles[0].Workspace+":/srv/shared/workspace\n") > strings.Index(a, live+":/srv/shared/workspace/proj") {
		t.Error("live mount precedes the workspace mount")
	}
}

func TestRunArgsWithNoPortsPublishesNothing(t *testing.T) {
	s := baseSpec(t)
	s.Ports = ""
	a := RunArgs(s, &strings.Builder{})
	if has(a, "-p") || !has(a, "-e", "TAU_PORTS=") {
		t.Errorf("args: %v", a)
	}
}

func TestPrepareCreatesDirs(t *testing.T) {
	s := baseSpec(t)
	repo := t.TempDir()
	if err := Prepare(s, repo, shipping()); err != nil {
		t.Fatal(err)
	}
	d0 := s.Profiles[0].Profile
	for _, d := range []string{s.Profiles[0].Workspace, d0.Scripts(), d0.Share(), d0.Treehouse(),
		filepath.Join(d0.PiDir(), "agent/skills"), filepath.Join(d0.PiDir(), "agent/treehouse")} {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			t.Errorf("%s not created", d)
		}
	}
}

func TestPrepareSeedsTrackedPiConfigOverTheRuntimeCopy(t *testing.T) {
	s := baseSpec(t)
	repo := t.TempDir()
	write(t, filepath.Join(repo, "pi-config/agent/skills/tau/SKILL.md"), "new\n")
	write(t, filepath.Join(repo, "pi-config/agent/sessions/private.jsonl"), "secret\n")
	write(t, filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/skills/tau/SKILL.md"), "old\n")
	write(t, filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/settings.json"), "{mine}\n")
	tracked := func(dir string) (Shipped, error) {
		if dir != filepath.Join(repo, "pi-config") {
			t.Errorf("asked for tracked files in %s", dir)
		}
		return Shipped{Files: []string{"agent/skills/tau/SKILL.md"}}, nil
	}
	if err := Prepare(s, repo, tracked); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/skills/tau/SKILL.md")); string(b) != "new\n" {
		t.Errorf("tracked file not refreshed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/settings.json")); string(b) != "{mine}\n" {
		t.Errorf("user file touched: %q", b)
	}
	if _, err := os.Stat(filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/sessions/private.jsonl")); !os.IsNotExist(err) {
		t.Error("an untracked file was copied")
	}
}

func TestPrepareRemovesTheStateOfARetiredExtension(t *testing.T) {
	s := baseSpec(t)
	old := filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/subagent-state")
	write(t, filepath.Join(old, "registry.json"), "[]\n")
	kept := filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/subagents/sa-x.jsonl")
	write(t, kept, "{}\n")
	if err := Prepare(s, t.TempDir(), shipping()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("the old subagent-sessions state survived")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("a subagent transcript was removed: %v", err)
	}
}

func TestPrepareRefusesTrackedPathsThatEscape(t *testing.T) {
	s := baseSpec(t)
	repo := t.TempDir()
	write(t, filepath.Join(repo, "outside"), "x")
	os.MkdirAll(filepath.Join(repo, "pi-config"), 0o755)
	for _, bad := range []string{"../outside", "/etc/passwd", "a/../../outside"} {
		err := Prepare(s, repo, shipping(bad))
		if err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(s.Profiles[0].Profile.PiDir()), "outside")); !os.IsNotExist(err) {
		t.Error("wrote outside the pi config dir")
	}
}

func TestPrepareSkipsWhenRepoAndRuntimeAreTheSameDir(t *testing.T) {
	s := baseSpec(t)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "pi-config"), 0o755)
	// The profile's pi directory is <Dir>/pi, so this makes it the repo's pi-config.
	os.Rename(filepath.Join(repo, "pi-config"), filepath.Join(repo, "pi"))
	s.Profiles[0].Profile = profile.Profile{Name: "default", Dir: repo, User: "pi", UID: 1000}
	srcRepo := filepath.Join(repo, "nested")
	os.MkdirAll(srcRepo, 0o755)
	os.Symlink(filepath.Join(repo, "pi"), filepath.Join(srcRepo, "pi-config"))
	repo = srcRepo
	called := false
	if err := Prepare(s, repo, func(string) (Shipped, error) { called = true; return Shipped{}, nil }); err != nil || called {
		t.Errorf("err %v called %v", err, called)
	}
}
func TestPrepareKeepsTheExecutableBitOfTrackedFiles(t *testing.T) {
	s := baseSpec(t)
	repo := t.TempDir()
	p := filepath.Join(repo, "pi-config/agent/bin/tool")
	write(t, p, "#!/bin/sh\n")
	os.Chmod(p, 0o755)
	if err := Prepare(s, repo, shipping("agent/bin/tool")); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/bin/tool"))
	if err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("mode %v err %v", st.Mode(), err)
	}
}

func TestPrepareFixesTheModeOfAnExistingFile(t *testing.T) {
	// os.WriteFile keeps the mode of a file that already exists, so the copy must set it.
	s := baseSpec(t)
	repo := t.TempDir()
	write(t, filepath.Join(repo, "pi-config/agent/bin/tool"), "new\n")
	os.Chmod(filepath.Join(repo, "pi-config/agent/bin/tool"), 0o755)
	write(t, filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/bin/tool"), "old\n") // written 0644
	if err := Prepare(s, repo, shipping("agent/bin/tool")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(s.Profiles[0].Profile.PiDir(), "agent/bin/tool")); st.Mode().Perm() != 0o755 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
}

func TestPrepareRemovesAFileTauStoppedShippingOnlyWhenTauWroteIt(t *testing.T) {
	s := baseSpec(t)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "pi-config"), 0o755)
	agent := filepath.Join(s.Profiles[0].Profile.PiDir(), "agent")
	write(t, filepath.Join(agent, "skills/old/SKILL.md"), "v1\n")
	write(t, filepath.Join(agent, "skills/edited/SKILL.md"), "mine\n")
	write(t, filepath.Join(agent, "skills/edited/notes.md"), "mine\n")
	retired := map[string][]Digest{
		"agent/skills/old/SKILL.md":    {DigestOf([]byte("v1\n")), DigestOf([]byte("v2\n"))},
		"agent/skills/edited/SKILL.md": {DigestOf([]byte("v1\n"))},
		"agent/skills/gone/SKILL.md":   {DigestOf([]byte("v1\n"))},
	}
	ship := func(string) (Shipped, error) { return Shipped{Retired: retired}, nil }
	if err := Prepare(s, repo, ship); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(agent, "skills/old")); !os.IsNotExist(err) {
		t.Errorf("a retired file tau wrote, or its empty directory, is still there: %v", err)
	}
	for _, kept := range []string{"skills/edited/SKILL.md", "skills/edited/notes.md"} {
		if b, _ := os.ReadFile(filepath.Join(agent, kept)); string(b) != "mine\n" {
			t.Errorf("%s, which the user changed or wrote, became %q", kept, b)
		}
	}
	if _, err := os.Stat(filepath.Join(agent, "skills")); err != nil {
		t.Errorf("removing a retired file removed a directory that holds others: %v", err)
	}
}

func TestPrepareRefusesRetiredPathsThatEscape(t *testing.T) {
	s := baseSpec(t)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "pi-config"), 0o755)
	ship := func(string) (Shipped, error) {
		return Shipped{Retired: map[string][]Digest{"../outside": {DigestOf(nil)}}}, nil
	}
	if err := Prepare(s, repo, ship); err == nil || !strings.Contains(err.Error(), "outside pi-config") {
		t.Errorf("err %v", err)
	}
}

func TestGitShippedListsEveryVersionOfEachFileNoLongerTracked(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	commit := func(files map[string]string) {
		t.Helper()
		for name, body := range files {
			write(t, filepath.Join(repo, name), body)
		}
		git("add", "-A")
		git("commit", "-q", "-m", "x")
	}
	git("init", "-q")
	commit(map[string]string{"pi-config/a": "v1\n", "pi-config/b": "b\n", "pi-config/d": "d\n", "outside": "o\n"})
	commit(map[string]string{"pi-config/a": "v2\n"})
	os.Remove(filepath.Join(repo, "pi-config/a"))
	os.Remove(filepath.Join(repo, "outside"))
	os.Rename(filepath.Join(repo, "pi-config/b"), filepath.Join(repo, "pi-config/c"))
	commit(nil)
	got, err := gitShipped(filepath.Join(repo, "pi-config"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Files, []string{"c", "d"}) {
		t.Errorf("files %v", got.Files)
	}
	want := map[string][]Digest{"a": {DigestOf([]byte("v2\n")), DigestOf([]byte("v1\n"))}, "b": {DigestOf([]byte("b\n"))}}
	if !reflect.DeepEqual(got.Retired, want) {
		t.Errorf("retired %v, want %v", got.Retired, want)
	}
}

func TestGitShippedRetiresNothingBeforeTheFirstCommit(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, "pi-config/a"), "a\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		c := exec.Command("git", args...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	got, err := gitShipped(filepath.Join(repo, "pi-config"))
	if err != nil || !reflect.DeepEqual(got.Files, []string{"a"}) || len(got.Retired) != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestRunArgsMountTheRulesReadOnlyOutsideTheHomes(t *testing.T) {
	s := baseSpec(t)
	s.Rules = t.TempDir()
	if a := RunArgs(s, &strings.Builder{}); !has(a, "-v", s.Rules+":"+RulesDir+":ro") {
		t.Errorf("rules not mounted read-only at %s: %v", RulesDir, a)
	}
}

func TestRunArgsSkipMissingRulesWithAWarning(t *testing.T) {
	s := baseSpec(t)
	s.Rules = filepath.Join(t.TempDir(), "gone")
	var warn strings.Builder
	a := RunArgs(s, &warn)
	if strings.Contains(strings.Join(a, " "), RulesDir) {
		t.Errorf("a missing rules directory was mounted: %v", a)
	}
	if !strings.Contains(warn.String(), s.Rules) {
		t.Errorf("no warning names the missing directory: %q", warn.String())
	}
}

func TestRunArgsMountNoRulesWhenNoneAreSet(t *testing.T) {
	if strings.Contains(strings.Join(RunArgs(baseSpec(t), &strings.Builder{}), " "), RulesDir) {
		t.Error("rules mounted with none set")
	}
}

func TestGitTrackedListsOnlyTrackedFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "tracked"), "x")
	write(t, filepath.Join(dir, "sub", "also"), "x")
	write(t, filepath.Join(dir, "untracked"), "x")
	for _, args := range [][]string{{"init", "-q"}, {"add", "tracked", "sub/also"}} {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	got, err := gitTracked(dir)
	if err != nil || !reflect.DeepEqual(got, []string{"sub/also", "tracked"}) {
		t.Errorf("got %v %v", got, err)
	}
	if _, err := gitTracked(t.TempDir()); err == nil {
		t.Error("a directory outside git gave no error")
	}
}
