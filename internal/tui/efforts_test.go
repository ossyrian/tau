package tui

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/ossyrian/tau/internal/theme"
)

// addEffort makes the effort svc with three decided events, 11111111,
// 22222222 and 33333333. The third holds an escape sequence, as an agent's
// text may.
func (f *fixture) addEffort() string {
	f.t.Helper()
	e, err := f.prof.Efforts.New("svc")
	if err != nil {
		f.t.Fatal(err)
	}
	lines := decided("11111111", "2026-12-10T09:00:00Z", "main", "one region", "svc:infra/main.tf:4") +
		decided("22222222", "2026-12-10T09:30:00Z", "main", "new repo", "github.com/o/svc") +
		decided("33333333", "2026-12-10T10:00:00Z", "sa-1", `red \u001b[31malert\u001b[0m`, "https://ci/run/9")
	if err := os.WriteFile(e.Path, []byte(lines), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return e.Path
}

// decided is a decided event as a line of a log, whose id starts with prefix.
func decided(prefix, ts, session, decision, evidence string) string {
	return `{"id":"` + prefix + `-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"` + ts + `","type":"decided",` +
		`"actor":{"kind":"agent","session":"` + session + `","session_id":"a1"},"phase":"code","decision":"` + decision +
		`","evidence":` + strconv.Quote(evidence) + `,"result":"ok"}` + "\n"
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
	for _, want := range []string{"svc", "-svc.jsonl", "BY", "WHAT", "11111111", "one region", "new repo", "sa-1", "red alert"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(m.View().Content, "\x1b[31malert") {
		t.Error("an agent's escape sequence reached the screen")
	}
}

func TestMarkedEventsGetFeedbackSentToTheChosenSession(t *testing.T) {
	f := newFixture(t)
	path := f.addEffort()
	before, _ := os.ReadFile(path)
	f.addSession("", "main")
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "tab", "x", "j", "j", "x", "f")
	if !strings.Contains(screen(m), "feedback on svc, events 11111111, 33333333") {
		t.Fatalf("no feedback input for the first and third events:\n%s", screen(m))
	}
	typeText(t, m, "wrong region")
	send(t, m, "enter")
	if !strings.Contains(screen(m), "+ new session") || !strings.Contains(screen(m), "○ main") {
		t.Fatalf("no session chooser:\n%s", screen(m))
	}
	send(t, m, "j", "enter")
	sent := f.sent()
	if len(sent) != 2 || !strings.Contains(sent[0], "Feedback on effort svc, events 11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f, 33333333-0b4d-4c1a-9e2f-7a6b5c4d3e2f of ~/efforts/") || !strings.Contains(sent[0], "wrong region") || !strings.Contains(sent[1], "Enter") {
		t.Errorf("sent %v", sent)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the feedback was written to the log")
	}
}

func TestFeedbackWithNoMarkGoesOnTheEventUnderTheCursorToANewSession(t *testing.T) {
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
	if !strings.Contains(created, "Feedback on effort svc, event 22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f of") {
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
	for l := range strings.SplitSeq(screen(m), "\n") {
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

func TestEExpandsTheEventUnderTheCursorAsYAMLAndHidesItAgain(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "tab", "j", "j", "e")
	out := screen(m)
	for _, want := range []string{"id: 33333333-", "session: sa-1", "decision: red alert"} {
		if !strings.Contains(out, want) {
			t.Errorf("the floating pane lacks %q:\n%s", want, out)
		}
	}
	for _, other := range []string{"decision: one region", "decision: new repo"} {
		if strings.Contains(out, other) {
			t.Errorf("the floating pane shows another event, %q:\n%s", other, out)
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
	for _, want := range []string{"name: svc", "file: 2026-", "events: 3", "sessions: []"} {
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
	entry := decided("11111111", "2026-12-10T09:00:00Z", "main", "split", strings.Join(parts, "\n"))
	if err := os.WriteFile(e.Path, []byte(entry), 0o644); err != nil {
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
	send(t, m, "tab", "j") // back to the list, then the next effort
	if len(sec.marked) != 0 {
		t.Errorf("marks survived the move: %v", sec.marked)
	}
}

func TestAAnnotatesTheEventUnderTheCursorFromAMenuAndCCommentsOnTheEffort(t *testing.T) {
	f := newFixture(t)
	f.addEffort()
	f.prof.Efforts.User = "reuben"
	m := newRoot(t, f)
	open(t, m, "efforts")
	send(t, m, "tab", "a")
	if miss := onScreen(m, "annotate event 11111111", "one region", "good", "bad", "neutral"); len(miss) > 0 {
		t.Fatalf("the verdict menu lacks %q:\n%s", miss, screen(m))
	}
	send(t, m, "j", "enter")
	if !strings.Contains(screen(m), "bad on event 11111111") {
		t.Fatalf("no comment dialog after bad:\n%s", screen(m))
	}
	send(t, m, "enter")
	send(t, m, "j", "a", "j", "j", "enter", "enter")
	if !strings.Contains(screen(m), "a neutral annotation needs a comment") {
		t.Fatalf("an empty neutral annotation was not refused in the dialog:\n%s", screen(m))
	}
	send(t, m, "esc")
	send(t, m, "j", "a", "enter")
	typeText(t, m, "right call")
	send(t, m, "enter", "c")
	typeText(t, m, "ship it")
	send(t, m, "enter")
	log, err := f.prof.Efforts.Read("svc")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if len(log.Events) != 6 || len(log.Bad) != 0 {
		t.Fatalf("%d events and bad lines %v, want 6 and none", len(log.Events), log.Bad)
	}
	for _, e := range log.Events[3:] {
		got = append(got, strings.Join(e.Cells(time.UTC)[2:7], "|"))
	}
	want := []string{
		"reuben|annotated||bad|event 11111111",
		"reuben|annotated||good: right call|event 33333333",
		"reuben|commented||ship it|",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the log gained\n%s\nwant\n%s\nA cancelled neutral annotation writes nothing.", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func pickedOut(m *Root, text string) bool {
	prefix := strings.SplitN(theme.Related.Render("\x00"), "\x00", 2)[0]
	for l := range strings.Lines(m.View().Content) {
		if strings.Contains(ansi.Strip(l), text) {
			return strings.Contains(l, prefix)
		}
	}
	return false
}

func TestASupersededDecisionSaysSoInTheLogAndWhenAnnotated(t *testing.T) {
	f := newFixture(t)
	path := f.addEffort()
	line := strings.Replace(decided("44444444", "2026-12-10T11:00:00Z", "main", "two regions", "o/svc@ce4efb1cd7"), `}`+"\n", `,"supersedes":["11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f"]}`+"\n", 1)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, line...), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newRoot(t, f)
	open(t, m, "efforts")
	if miss := onScreen(m, "SUPERS", "ok      444444…"); len(miss) > 0 {
		t.Errorf("the log lacks %q:\n%s", miss, screen(m))
	}
	send(t, m, "tab")
	if !pickedOut(m, "two re") {
		t.Errorf("with the cursor on the superseded decision, the decision that superseded it is not picked out:\n%q", m.View().Content)
	}
	send(t, m, "j")
	if pickedOut(m, "two re") {
		t.Error("with the cursor off the superseded decision, the decision that superseded it is still picked out")
	}
	send(t, m, "k", "a")
	if miss := onScreen(m, "annotate event 11111111", "no longer holds: event 44444444 superseded it"); len(miss) > 0 {
		t.Errorf("the verdict menu lacks %q:\n%s", miss, screen(m))
	}
}

func TestMovingBetweenEffortsWithAndWithoutASupersededDecision(t *testing.T) {
	f := newFixture(t)
	path := f.addEffort()
	line := strings.Replace(decided("44444444", "2026-12-10T11:00:00Z", "main", "two regions", "o/svc@ce4efb1cd7"), `}`+"\n", `,"supersedes":["11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f"]}`+"\n", 1)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, line...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.prof.Efforts.New("web"); err != nil {
		t.Fatal(err)
	}
	m := newRoot(t, f)
	open(t, m, "efforts")
	for _, k := range []string{"down", "up", "down"} {
		send(t, m, k)
		if strings.Contains(screen(m), "SUPERS") != strings.Contains(screen(m), "two re") {
			t.Errorf("after %s, the log and its columns disagree:\n%s", k, screen(m))
		}
	}
}
