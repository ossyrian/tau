package tau

import (
	"path/filepath"
	"testing"

	"github.com/ossyrian/tau/internal/container"
)

func TestEachProfileMountsItsWorkspaceWhereItsModeSays(t *testing.T) {
	f := newFixture(t, "workspaces:\n  live:\n    proj: /src/proj\n")
	f.newProfile("work", "workspaces:\n  mode: shared\n  live:\n    mine: /src/mine\n")
	f.newProfile("play", "workspaces:\n  live:\n    other: ~/dev/other\n")
	ms, err := f.tau.members()
	if err != nil || len(ms) != 3 || ms[0].Profile.Name != "default" {
		t.Fatalf("got %+v %v", ms, err)
	}
	root := f.tau.Profiles.Root
	want := map[string]struct{ host, dest, live string }{
		"default": {filepath.Join(root, "workspace"), container.SharedWorkspace, "/src/proj"},
		"work":    {"", container.SharedWorkspace, "/src/mine"},
		"play":    {filepath.Join(root, "profiles", "play", "workspace"), "/srv/profiles/play/workspace", "~/dev/other"},
	}
	for _, m := range ms {
		w := want[m.Profile.Name]
		if m.Workspace != w.host || m.WorkspaceDest != w.dest || len(m.Live) != 1 {
			t.Errorf("%s: %+v", m.Profile.Name, m)
		}
		for _, src := range m.Live {
			if src != w.live {
				t.Errorf("%s: live %v", m.Profile.Name, m.Live)
			}
		}
	}
}

func TestABrokenWorkspacesSectionIsAnErrorNotASilentDefault(t *testing.T) {
	f := newFixture(t, "")
	f.newProfile("work", "workspaces:\n  mode: sometimes\n")
	if _, err := f.tau.members(); err == nil {
		t.Error("a bad mode was accepted")
	}
}

func TestEachProfilesWorkspaceStoreWorksOnItsOwnDirectoryAndMount(t *testing.T) {
	f := newFixture(t, "")
	root := f.tau.Profiles.Root
	def := f.profile("").Workspaces
	work := f.newProfile("work", "workspaces:\n  mode: shared\n").Workspaces
	play := f.newProfile("play", "").Workspaces
	if def.Root != filepath.Join(root, "workspace") || def.Mount != "/workspace" || def.Dir != root {
		t.Errorf("default: %+v", def)
	}
	if work.Root != def.Root || work.Mount != "/workspace" || work.Dir != filepath.Join(root, "profiles", "work") {
		t.Errorf("shared profile: %+v", work)
	}
	if play.Root != filepath.Join(root, "profiles", "play", "workspace") || play.Mount != "/srv/profiles/play/workspace" {
		t.Errorf("isolated profile: %+v", play)
	}
	if def.Clone == nil || def.Merge == nil {
		t.Error("the store cannot copy")
	}
}

func TestRepoDirPrefersTheGivenDirectory(t *testing.T) {
	if got := RepoDir("/somewhere"); got != "/somewhere" {
		t.Errorf("got %q", got)
	}
	if got := RepoDir(""); got == "" {
		t.Error("no fallback")
	}
}
