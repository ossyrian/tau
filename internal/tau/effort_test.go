package tau

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ossyrian/tau/internal/container"
	"github.com/ossyrian/tau/internal/dockertest"
	"github.com/ossyrian/tau/internal/effort"
)

// effortWithLog makes the effort "svc" with two entries, on lines 1 and 2.
func effortWithLog(t *testing.T, p *Profile) effort.Effort {
	t.Helper()
	e, err := p.Efforts.New("svc")
	if err != nil {
		t.Fatal(err)
	}
	agent := `"type":"decided","actor":{"kind":"agent","session":"main","session_id":"a1"},`
	lines := `{"id":"11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T09:00:00Z",` + agent + `"phase":"infra","decision":"one region","evidence":"svc:infra/main.tf:4","result":"applied"}` + "\n" +
		`{"id":"22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T09:30:00Z",` + agent + `"phase":"code","decision":"new repo","evidence":"github.com/o/svc","result":"open"}` + "\n"
	if err := os.WriteFile(e.Path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestEachProfileKeepsItsOwnEfforts(t *testing.T) {
	f := newFixture(t, "")
	def, work := f.profile(""), f.newProfile("work", "")
	if def.Efforts.Dir != def.Profile.Efforts() || def.Efforts.StateDir != def.Profile.EffortState() {
		t.Errorf("default: %+v", def.Efforts)
	}
	if work.Efforts.Dir == def.Efforts.Dir || work.Efforts.StateDir == def.Efforts.StateDir {
		t.Errorf("profiles share efforts: %+v %+v", def.Efforts, work.Efforts)
	}
}

func TestANewSessionWorksOnItsEffortAndAKilledOneOnNone(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	effortWithLog(t, p)
	if _, err := p.NewSession("main", "ghost"); err == nil || len(f.docker.State.Sessions["pi"]) != 0 {
		t.Fatalf("an unknown effort: %v, sessions %v", err, f.docker.State.Sessions)
	}
	if _, err := p.NewSession("main", "svc"); err != nil {
		t.Fatal(err)
	}
	if got := worksOn(t, f, "default/main"); got != "svc" {
		t.Errorf("main works on %q", got)
	}
	if _, err := p.NewSession("main", ""); err == nil {
		t.Fatal("a second main started")
	}
	if got := worksOn(t, f, "default/main"); got != "svc" {
		t.Error("a failed start took the running session's effort")
	}
	if _, err := p.KillSession("main"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Profile.EffortState(), "main")); err == nil {
		t.Error("a killed session left its state file")
	}
}

// worksOn is the effort the session with key works on, as tau shows it.
func worksOn(t *testing.T, f *fixture, key string) string {
	t.Helper()
	infos, _, err := f.tau.Snapshot(1)
	if err != nil {
		t.Fatal(err)
	}
	efforts, err := f.tau.SessionEfforts(infos)
	if err != nil {
		t.Fatal(err)
	}
	return efforts[key]
}

// TestANewSessionNeverInheritsAGoneSessionsEffort plays a session named main
// that was lost in a restart and left its state file behind.
func TestANewSessionNeverInheritsAGoneSessionsEffort(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	effortWithLog(t, p)
	if _, err := p.Efforts.Activate("svc", "main", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.NewSession("main", ""); err != nil {
		t.Fatal(err)
	}
	if got := worksOn(t, f, "default/main"); got != "" {
		t.Errorf("the new main inherited the old main's effort %q", got)
	}
}

func TestADeactivatedSessionsSubagentsWorkOnNoEffort(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	effortWithLog(t, p)
	f.docker.AddSession("pi", "main")
	p.ActivateEffort("svc", "main")
	main := f.docker.State.Sessions["pi"][0]
	f.docker.State.Sessions["pi"] = append(f.docker.State.Sessions["pi"],
		dockertest.Session{Name: "sa-1", Created: main.Created + 5, EffortFrom: "main@" + strconv.FormatInt(main.Created, 10)})
	if was, ok, err := p.DeactivateEffort("main"); err != nil || !ok || was.Name != "svc" {
		t.Fatalf("deactivate %+v %v %v", was, ok, err)
	}
	for _, key := range []string{"default/main", "default/sa-1"} {
		if got := worksOn(t, f, key); got != "" {
			t.Errorf("%s works on %q after main was deactivated", key, got)
		}
	}
}

func TestActivatingAnEffortNeedsARunningSession(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	effortWithLog(t, p)
	if _, err := p.ActivateEffort("svc", "ghost"); err == nil {
		t.Error("activated an effort for a session that does not exist")
	}
	f.docker.AddSession("pi", "main")
	if _, err := p.ActivateEffort("svc", "main"); err != nil {
		t.Fatal(err)
	}
	if got := worksOn(t, f, "default/main"); got != "svc" {
		t.Errorf("main works on %q", got)
	}
}

func TestSessionEffortsCoverEveryProfileAndFollowSubagentChains(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	def, work := f.profile(""), f.newProfile("work", "")
	effortWithLog(t, def)
	if _, err := work.Efforts.New("docs"); err != nil {
		t.Fatal(err)
	}
	f.docker.AddSession("pi", "main")
	f.docker.AddSession(work.User, "main")
	def.ActivateEffort("svc", "main")
	work.ActivateEffort("docs", "main")
	main := f.docker.State.Sessions["pi"][0]
	f.docker.State.Sessions["pi"] = append(f.docker.State.Sessions["pi"],
		dockertest.Session{Name: "sa-1", Created: main.Created + 5, EffortFrom: "main@" + strconv.FormatInt(main.Created, 10)},
		dockertest.Session{Name: "sa-fake", Created: main.Created + 6, EffortFrom: "main@1"},
	)
	for key, want := range map[string]string{"default/main": "svc", "work/main": "docs", "default/sa-1": "svc", "default/sa-fake": ""} {
		if got := worksOn(t, f, key); got != want {
			t.Errorf("%s works on %q, want %q", key, got, want)
		}
	}
}

func TestRecreatingOrStoppingTheContainerEndsEveryAssignment(t *testing.T) {
	for _, act := range []func(*Tau) (container.Outcome, error){(*Tau).Restart, (*Tau).Stop} {
		f := newFixture(t, "")
		if _, err := f.tau.Start(); err != nil {
			t.Fatal(err)
		}
		p := f.profile("")
		effortWithLog(t, p)
		p.Efforts.Activate("svc", "main", time.Unix(1, 0))
		if _, err := act(f.tau); err != nil {
			t.Fatal(err)
		}
		if list, _ := p.Efforts.List(); len(list[0].Sessions) != 0 {
			t.Errorf("assignments survived: %v", list[0].Sessions)
		}
	}
}

func TestFeedbackGoesToTheSessionTyped(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	f.docker.AddSession("pi", "main")
	effortWithLog(t, p)
	to, err := p.SendFeedback("svc", []string{"2222"}, "use the org's template", "main")
	if err != nil || to != "main" {
		t.Fatalf("to %q err %v", to, err)
	}
	var sent string
	for _, c := range f.docker.Calls {
		if slices.Contains(c, "send-keys") {
			sent = strings.Join(c, " ")
		}
	}
	if !strings.Contains(sent, "Feedback on effort svc, event 22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f of ~/efforts/") || !strings.HasSuffix(sent, "Enter") {
		t.Errorf("sent %q", sent)
	}
}

func TestFeedbackToNoSessionStartsOneWithItAsThePrompt(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	effortWithLog(t, p)
	to, err := p.SendFeedback("svc", []string{"1111", "22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f"}, "too many regions", "")
	if err != nil || to == "" {
		t.Fatalf("to %q err %v", to, err)
	}
	var created string
	for _, c := range f.docker.Calls {
		if slices.Contains(c, "new-session") {
			created = c[len(c)-1]
		}
	}
	if !strings.Contains(created, "pi -- 'Feedback on effort svc, events 11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f, 22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f of ") {
		t.Errorf("new session runs %q", created)
	}
}

func TestFeedbackNeedsANoteAndEventsOfTheLog(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	f.docker.AddSession("pi", "main")
	effortWithLog(t, p)
	for _, c := range []struct {
		refs []string
		note string
		want string
	}{
		{nil, "x", "pick at least one event"},
		{[]string{"1111"}, "  ", "the feedback is empty"},
		{[]string{"3333"}, "x", "no event 3333"},
	} {
		if _, err := p.SendFeedback("svc", c.refs, c.note, "main"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v %q: %v", c.refs, c.note, err)
		}
	}
	for _, c := range f.docker.Calls {
		if slices.Contains(c, "send-keys") {
			t.Errorf("sent despite the error: %v", c)
		}
	}
}

func TestFeedbackIsNotWrittenToTheLog(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	f.docker.AddSession("pi", "main")
	e := effortWithLog(t, p)
	before, _ := os.ReadFile(e.Path)
	if _, err := p.SendFeedback("svc", []string{"1111"}, "no", "main"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(e.Path); string(after) != string(before) {
		t.Errorf("the log changed:\n%s", after)
	}
}
