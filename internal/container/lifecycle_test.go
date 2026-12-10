package container

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/dockertest"
)

func newLC(t *testing.T, d *dockertest.Docker) *Lifecycle {
	t.Helper()
	return &Lifecycle{D: d, Spec: baseSpec(t), Repo: t.TempDir(), Stderr: &strings.Builder{}}
}

func ran(d *dockertest.Docker, first string) int {
	n := 0
	for _, c := range d.Calls {
		if c[0] == first {
			n++
		}
	}
	return n
}

func TestCreateMakesTheHostDirectoriesBeforeDockerRun(t *testing.T) {
	d := &dockertest.Docker{}
	lc := newLC(t, d)
	if err := lc.Create(lc.Spec.Profiles, ""); err != nil {
		t.Fatal(err)
	}
	m := lc.Spec.Profiles[0]
	for _, dir := range []string{m.Workspace, m.Profile.Scripts(), m.Profile.Share(), m.Profile.Treehouse()} {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			t.Errorf("%s missing", dir)
		}
	}
	if !d.State.Running {
		t.Error("no container")
	}
}

func TestCreateReplacesAnExistingContainer(t *testing.T) {
	d := &dockertest.Docker{}
	d.Start()
	lc := newLC(t, d)
	if err := lc.Create(lc.Spec.Profiles, ""); err != nil {
		t.Fatal(err)
	}
	if ran(d, "rm") != 1 || ran(d, "run") != 1 {
		t.Errorf("calls %v", d.Did())
	}
}

func TestCreateReportsDockerRunFailure(t *testing.T) {
	d := &dockertest.Docker{Fail: "daemon down"}
	lc := newLC(t, d)
	if err := lc.Create(lc.Spec.Profiles, ""); err == nil || !strings.Contains(err.Error(), "daemon down") {
		t.Fatalf("got %v", err)
	}
}

func TestCreateStopsBeforeDockerWhenPiConfigCannotBeListed(t *testing.T) {
	d := &dockertest.Docker{}
	lc := newLC(t, d)
	write(t, filepath.Join(lc.Repo, "pi-config", "x"), "x")
	if err := lc.Create(lc.Spec.Profiles, ""); err == nil || !strings.Contains(err.Error(), "git ls-files") {
		t.Fatalf("got %v", err)
	}
	if ran(d, "run") != 0 {
		t.Error("ran docker after a prepare failure")
	}
}

func TestStopRemovesAStoppedContainerToo(t *testing.T) {
	d := &dockertest.Docker{State: dockertest.State{Exists: true}}
	got, _ := newLC(t, d).Stop()
	if ran(d, "rm") != 1 || got != Stopped {
		t.Errorf("outcome %q", got)
	}
}

func TestStopWithNoContainer(t *testing.T) {
	d := &dockertest.Docker{}
	got, err := newLC(t, d).Stop()
	if err != nil || got != NotRunning || ran(d, "rm") != 0 {
		t.Errorf("err %v outcome %q", err, got)
	}
}

func TestStopReportsRemoveFailure(t *testing.T) {
	lc := newLC(t, &dockertest.Docker{State: dockertest.State{Exists: true}})
	lc.D = failOn{lc.D, "rm"}
	if got, err := lc.Stop(); err == nil || got != "" {
		t.Errorf("err %v outcome %q", err, got)
	}
}

// failOn fails the calls whose first argument is first.
type failOn struct {
	Docker
	first string
}

func (f failOn) Output(args ...string) (string, error) {
	if args[0] == f.first {
		return "", dockertest.Error(f.first + " failed")
	}
	return f.Docker.Output(args...)
}

func TestOutcomeTextIsForPeopleAndTheTokenIsForScripts(t *testing.T) {
	for o, want := range map[Outcome][2]string{
		Started: {"started", ""}, AlreadyRunning: {"already running", ""},
		Stopped: {"stopped", "sessions lost"}, NotRunning: {"not running", ""},
		Restarted: {"restarted", "previous sessions lost"},
	} {
		if text, hint := o.Text(); text != want[0] || hint != want[1] {
			t.Errorf("%s: %q %q", o, text, hint)
		}
		if strings.ContainsAny(string(o), " \t\n") {
			t.Errorf("token %q has whitespace", o)
		}
	}
}
