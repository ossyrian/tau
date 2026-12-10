package tui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// addEffort makes the effort svc with three entries, on lines 1 to 3. The
// third holds an escape sequence, as an agent's text may.
func (f *fixture) addEffort() string {
	f.t.Helper()
	e, err := f.prof.Efforts.New("svc")
	if err != nil {
		f.t.Fatal(err)
	}
	lines := `{"ts":"2026-12-10T09:00:00Z","session":"main","session_id":"a1","phase":"infra","decision":"one region","evidence":"infra/main.tf:4","result":"applied"}` + "\n" +
		`{"ts":"2026-12-10T09:30:00Z","session":"main","session_id":"a1","phase":"code","decision":"new repo","evidence":"github.com/o/svc","result":"open"}` + "\n" +
		`{"ts":"2026-12-10T10:00:00Z","session":"sa-1","session_id":"b2","phase":"code","decision":"red \u001b[31malert\u001b[0m","evidence":"ci/run/9","result":"green"}` + "\n"
	if err := os.WriteFile(e.Path, []byte(lines), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return e.Path
}

// worksOn is the effort the session with key works on, as tau shows it.
func (f *fixture) worksOn(key string) string {
	f.t.Helper()
	infos, _, err := f.tau.Snapshot(1)
	if err != nil {
		f.t.Fatal(err)
	}
	efforts, err := f.tau.SessionEfforts(infos)
	if err != nil {
		f.t.Fatal(err)
	}
	return efforts[key]
}

// typeText types each character of text.
func typeText(t *testing.T, m *Root, text string) {
	t.Helper()
	for _, r := range text {
		k := string(r)
		if r == ' ' {
			k = "space"
		}
		send(t, m, k)
	}
}

func TestShortTimesNeverReadNegative(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-38 * time.Minute: "0s", 0: "0s", 12 * time.Second: "12s", 5 * time.Minute: "5m", 90 * time.Minute: "1h 30m",
	} {
		if got := short(d); got != want {
			t.Errorf("short(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestTheEffortsSectionShowsEachEffortAndItsLogAsATable(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	m := newRoot(t, f)
	open(t, m, "efforts")
	out := screen(m)
	for _, want := range []string{"svc", "-svc.jsonl", "SESSION", "DECISION", "one region", "new repo", "sa-1", "red alert"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(m.View().Content, "\x1b[31malert") {
		t.Error("an agent's escape sequence reached the screen")
	}
}

func TestMarkedLinesGetFeedbackSentToTheChosenSession(t *testing.T) {
	f := newFixture(t)
	path := f.addEffort()
	before, _ := os.ReadFile(path)
	f.addSession("", "main")
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "tab", "x", "j", "j", "x", "f")
	if !strings.Contains(screen(m), "feedback on svc, lines 1, 3") {
		t.Fatalf("no feedback input for lines 1 and 3:\n%s", screen(m))
	}
	typeText(t, m, "wrong region")
	send(t, m, "enter")
	if !strings.Contains(screen(m), "+ new session") || !strings.Contains(screen(m), "○ main") {
		t.Fatalf("no session chooser:\n%s", screen(m))
	}
	send(t, m, "j", "enter")
	sent := f.sent()
	if len(sent) != 2 || !strings.Contains(sent[0], "Feedback on effort svc, lines 1, 3 of ~/efforts/") || !strings.Contains(sent[0], "wrong region") || !strings.Contains(sent[1], "Enter") {
		t.Errorf("sent %v", sent)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the feedback was written to the log")
	}
}

func TestFeedbackWithNoMarkGoesOnTheLineUnderTheCursorToANewSession(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "tab", "j", "f")
	typeText(t, m, "no")
	send(t, m, "enter", "enter")
	var created string
	for _, c := range f.docker.Calls {
		if slices.Contains(c, "new-session") {
			created = c[len(c)-1]
		}
	}
	if !strings.Contains(created, "Feedback on effort svc, line 2 of") {
		t.Errorf("new session runs %q", created)
	}
}

func TestNStartsAnEffortAndAAndUAssignItToASession(t *testing.T) {
	f := newFixture(t)
	f.addSession("", "main")
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "n")
	typeText(t, m, "docs")
	send(t, m, "enter")
	if _, err := f.prof.Efforts.Get("docs"); err != nil {
		t.Fatal(err)
	}
	send(t, m, "a", "enter")
	if got := f.worksOn("default/main"); got != "docs" {
		t.Fatalf("main works on %q", got)
	}
	if !strings.Contains(screen(m), "docs") || !strings.Contains(screen(m), "main") {
		t.Errorf("the list does not show main on docs:\n%s", screen(m))
	}
	send(t, m, "u", "enter")
	if got := f.worksOn("default/main"); got != "" {
		t.Errorf("u left main on %q", got)
	}
}

func TestTheSessionsListShowsEachSessionsEffort(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	f.addSession("", "main")
	f.addSession("", "spare")
	if _, err := f.prof.ActivateEffort("svc", "main"); err != nil {
		t.Fatal(err)
	}
	m := newRoot(t, f)
	open(t, m, "sessions")
	var header, mainRow string
	for _, l := range strings.Split(screen(m), "\n") {
		switch {
		case strings.Contains(l, "EFFORT"):
			header = l
		case strings.Contains(l, "default  main "):
			mainRow = l
		}
	}
	if header == "" || !strings.Contains(mainRow, "svc") {
		t.Errorf("header %q\nmain %q\n%s", header, mainRow, screen(m))
	}
}

func TestEExpandsTheLogLineUnderTheCursorAsYAMLAndHidesItAgain(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "tab", "j", "j", "e")
	out := screen(m)
	for _, want := range []string{"line: 3", "session_id: b2", "decision: red alert"} {
		if !strings.Contains(out, want) {
			t.Errorf("the floating pane lacks %q:\n%s", want, out)
		}
	}
	for _, other := range []string{"decision: one region", "decision: new repo"} {
		if strings.Contains(out, other) {
			t.Errorf("the floating pane shows another line, %q:\n%s", other, out)
		}
	}
	if strings.Contains(m.View().Content, "\x1b[31malert") {
		t.Error("an agent's escape sequence reached the screen")
	}
	send(t, m, "e")
	if strings.Contains(screen(m), "session_id:") {
		t.Errorf("e again left the floating pane open:\n%s", screen(m))
	}
	send(t, m, "e", "esc")
	if strings.Contains(screen(m), "session_id:") {
		t.Errorf("esc left the floating pane open:\n%s", screen(m))
	}
}

func TestEInTheListExpandsTheEffortUnderTheCursor(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "e")
	out := screen(m)
	for _, want := range []string{"name: svc", "file: 2026-", "entries: 3", "sessions: []"} {
		if !strings.Contains(out, want) {
			t.Errorf("the floating pane lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "decision:") {
		t.Errorf("the floating pane shows a log line:\n%s", out)
	}
}

func TestAnExpandedLineTallerThanTheScreenScrolls(t *testing.T) {
	f := newFixture(t)
	e, err := f.prof.Efforts.New("long")
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]string, 40)
	for i := range parts {
		parts[i] = fmt.Sprintf("part %d", i+1)
	}
	entry := fmt.Sprintf(`{"ts":"2026-12-10T09:00:00Z","session":"main","session_id":"a1","phase":"code","decision":"split","evidence":%q,"result":"r"}`, strings.Join(parts, "\n"))
	if err := os.WriteFile(e.Path, []byte(entry+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "tab", "e")
	if out := screen(m); !strings.Contains(out, "part 1 ") || strings.Contains(out, "part 40") {
		t.Fatalf("the floating pane does not start at the top:\n%s", out)
	}
	for range 40 {
		send(t, m, "j")
	}
	if !strings.Contains(screen(m), "part 40") {
		t.Errorf("j does not scroll the floating pane:\n%s", screen(m))
	}
}

func TestMovingToAnotherEffortClearsTheMarks(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	if _, err := f.prof.Efforts.New("docs"); err != nil {
		t.Fatal(err)
	}
	m := newRoot(t, f)
	open(t, m, "efforts")
	sec, ok := m.sections[m.active].(*effortsSection)
	if !ok {
		t.Fatal("not the efforts section")
	}
	if sec.shown != "svc" {
		t.Fatalf("the log of %q is shown first, want svc", sec.shown)
	}
	send(t, m, "tab", "x")
	if len(sec.marked) != 1 {
		t.Fatalf("marked %v", sec.marked)
	}
	send(t, m, "tab", "tab", "j")
	if len(sec.marked) != 0 {
		t.Errorf("marks survived the move: %v", sec.marked)
	}
}
