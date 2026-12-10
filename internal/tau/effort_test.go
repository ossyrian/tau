package tau

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/effort"
)

// effortWithLog makes the effort "svc" with two entries, on lines 1 and 2.
func effortWithLog(t *testing.T, p *Profile) effort.Effort {
	t.Helper()
	e, err := p.Efforts.New("svc")
	if err != nil {
		t.Fatal(err)
	}
	lines := `{"ts":"2026-12-10T09:00:00Z","session":"main","phase":"infra","decision":"one region","evidence":"infra/main.tf:4","result":"applied"}` + "\n" +
		`{"ts":"2026-12-10T09:30:00Z","session":"main","phase":"code","decision":"new repo","evidence":"github.com/o/svc","result":"open"}` + "\n"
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
	if e, ok, _ := p.Efforts.Of("main"); !ok || e.Name != "svc" {
		t.Errorf("main works on %+v %v", e, ok)
	}
	if _, err := p.NewSession("main", ""); err == nil {
		t.Fatal("a second main started")
	}
	if _, ok, _ := p.Efforts.Of("main"); !ok {
		t.Error("a failed start took the running session's effort")
	}
	if _, err := p.KillSession("main"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := p.Efforts.Of("main"); ok {
		t.Error("a killed session still works on its effort")
	}
}

// TestANewSessionNeverInheritsAGoneSessionsEffort plays a session named main
// that was lost in a restart and left its state file behind.
func TestANewSessionNeverInheritsAGoneSessionsEffort(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	effortWithLog(t, p)
	if _, err := p.Efforts.Activate("svc", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.NewSession("main", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := p.Efforts.Of("main"); ok {
		t.Error("the new main inherited the old main's effort")
	}
}

func TestSessionEffortsCoverEveryProfile(t *testing.T) {
	f := newFixture(t, "")
	def, work := f.profile(""), f.newProfile("work", "")
	effortWithLog(t, def)
	if _, err := work.Efforts.New("docs"); err != nil {
		t.Fatal(err)
	}
	def.Efforts.Activate("svc", "main")
	work.Efforts.Activate("docs", "main")
	got, err := f.tau.SessionEfforts()
	if err != nil || got["default/main"] != "svc" || got["work/main"] != "docs" || len(got) != 2 {
		t.Errorf("got %v %v", got, err)
	}
}

func TestFeedbackGoesToTheSessionTyped(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	f.docker.AddSession("pi", "main")
	effortWithLog(t, p)
	to, err := p.SendFeedback("svc", []int{2}, "use the org's template", "main")
	if err != nil || to != "main" {
		t.Fatalf("to %q err %v", to, err)
	}
	var sent string
	for _, c := range f.docker.Calls {
		if slices.Contains(c, "send-keys") {
			sent = strings.Join(c, " ")
		}
	}
	if !strings.Contains(sent, "Feedback on effort svc, line 2 of ~/efforts/") || !strings.HasSuffix(sent, "Enter") {
		t.Errorf("sent %q", sent)
	}
}

func TestFeedbackToNoSessionStartsOneWithItAsThePrompt(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	effortWithLog(t, p)
	to, err := p.SendFeedback("svc", []int{1, 2}, "too many regions", "")
	if err != nil || to == "" {
		t.Fatalf("to %q err %v", to, err)
	}
	var created string
	for _, c := range f.docker.Calls {
		if slices.Contains(c, "new-session") {
			created = c[len(c)-1]
		}
	}
	if !strings.Contains(created, "pi -- 'Feedback on effort svc, lines 1, 2 of ") {
		t.Errorf("new session runs %q", created)
	}
}

func TestFeedbackNeedsANoteAndLinesThatAreEntries(t *testing.T) {
	f := newFixture(t, "")
	f.docker.Start()
	p := f.profile("")
	f.docker.AddSession("pi", "main")
	effortWithLog(t, p)
	for _, c := range []struct {
		lines []int
		note  string
		want  string
	}{
		{nil, "x", "pick at least one line"},
		{[]int{1}, "  ", "the feedback is empty"},
		{[]int{3}, "x", "line 3 is not an entry"},
	} {
		if _, err := p.SendFeedback("svc", c.lines, c.note, "main"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v %q: %v", c.lines, c.note, err)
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
	if _, err := p.SendFeedback("svc", []int{1}, "no", "main"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(e.Path); string(after) != string(before) {
		t.Errorf("the log changed:\n%s", after)
	}
}
