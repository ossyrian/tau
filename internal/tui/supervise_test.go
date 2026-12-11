package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestASessionWaitsWhenItsScreenStopsChangingAfterWork(t *testing.T) {
	s := newSupervisor()
	t0 := time.Unix(1000, 0)
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	steps := []struct {
		sec     int
		screen  string
		want    activity
		started bool
		why     string
	}{
		{0, "prompt", idle, false, "first sight: nothing to compare with"},
		{2, "prompt", idle, false, "never seen working"},
		{4, "thinking.", working, false, "the screen changed"},
		{6, "thinking..", working, false, "it changed again"},
		{8, "done", working, false, "it changed again"},
		{10, "done", working, false, "still for 2s: inside the settle period"},
		{11, "done", waiting, true, "still for 3s: settled"},
		{13, "done", waiting, false, "reported once"},
		{15, "more output", working, false, "the agent went on"},
	}
	for _, st := range steps {
		started := s.observe(at(st.sec), map[string][]string{"default/a": {st.screen}})
		if got := s.state("default/a"); got != st.want || (len(started) > 0) != st.started {
			t.Fatalf("t=%ds (%s): state %v started %v, want %v %v", st.sec, st.why, got, started, st.want, st.started)
		}
	}
}

func TestLookingAtAWaitingSessionClearsItAndAnEndedOneIsForgotten(t *testing.T) {
	s := newSupervisor()
	t0 := time.Unix(1000, 0)
	s.observe(t0, map[string][]string{"default/a": {"x"}, "default/b": {"x"}})
	s.observe(t0.Add(time.Second), map[string][]string{"default/a": {"y"}, "default/b": {"y"}})
	s.observe(t0.Add(time.Hour), map[string][]string{"default/a": {"y"}, "default/b": {"y"}})
	if got := s.waiting(); !slices.Equal(got, []string{"default/a", "default/b"}) {
		t.Fatalf("waiting %v", got)
	}
	s.acknowledge("default/a")
	if s.state("default/a") != idle || !slices.Equal(s.waiting(), []string{"default/b"}) {
		t.Errorf("after looking: %v", s.waiting())
	}
	s.observe(t0.Add(2*time.Hour), map[string][]string{"default/a": {"y"}})
	if len(s.waiting()) != 0 || s.state("default/b") != idle {
		t.Errorf("an ended session is still waiting: %v", s.waiting())
	}
}

// supervised is an interface on home over one session, "main", that worked
// and then stopped. Settling takes no time, so two polls make it wait.
func supervised(t *testing.T) (*fixture, *Root) {
	t.Helper()
	old := settle
	settle = 0
	t.Cleanup(func() { settle = old })
	f := newFixture(t)
	f.addSession("", "main")
	m := newRoot(t, f)
	f.docker.State.Screens = map[string]string{"main": "thinking"}
	drive(t, m, pollMsg{m.pollGen})
	drive(t, m, pollMsg{m.pollGen})
	return f, m
}

func TestAStoppedAgentShowsOnHomeInTheTitleAndOnTheMenu(t *testing.T) {
	_, m := supervised(t)
	v := m.View()
	if v.WindowTitle != "tau · 1 waiting" {
		t.Errorf("title %q", v.WindowTitle)
	}
	out := screen(m)
	needs, row, container := strings.Index(out, "needs you"), strings.Index(out, "◆ main"), strings.Index(out, "container  ")
	if needs < 0 || row < needs || container < row || !strings.Contains(out, "waiting for you") {
		t.Errorf("home does not lead with main waiting:\n%s", out)
	}
	if !strings.Contains(out, "sessions  1") {
		t.Errorf("the menu has no badge on sessions:\n%s", out)
	}
}

func TestASubagentThatStopsIsNotWaitingForTheUser(t *testing.T) {
	old := settle
	settle = 0
	t.Cleanup(func() { settle = old })
	f := newFixture(t)
	f.addSession("", "sa-tester-f35a")
	m := newRoot(t, f)
	f.docker.State.Screens = map[string]string{"sa-tester-f35a": "thinking"}
	drive(t, m, pollMsg{m.pollGen})
	drive(t, m, pollMsg{m.pollGen})
	if got := m.sup.waiting(); len(got) != 0 {
		t.Errorf("a subagent reports to the session that started it, not to the user: %v", got)
	}
}

func TestWOpensTheWaitingSessionWithItsScreenFocusedAndThatClearsIt(t *testing.T) {
	_, m := supervised(t)
	send(t, m, "w")
	s, ok := m.sections[m.active].(*sessions)
	if !ok || m.focus != 1 || s.Looking() != "default/main" {
		t.Fatalf("section %s focus %d", m.sections[m.active].Name(), m.focus)
	}
	if m.View().WindowTitle != "tau" || len(m.sup.waiting()) != 0 {
		t.Errorf("still waiting after the user looked: %q", m.View().WindowTitle)
	}
	send(t, m, "i", "y")
	if !isTyping(s) {
		t.Error("i does not answer the session at once")
	}
}

func TestWWithNothingWaitingSaysSo(t *testing.T) {
	m := newRoot(t, newFixture(t))
	send(t, m, "w")
	if !strings.Contains(screen(m), "no session is waiting for you") || m.active != 0 {
		t.Errorf("active %d\n%s", m.active, screen(m))
	}
}

func TestABlurredWindowRingsWhenASessionStartsWaitingAndDoesNotClearIt(t *testing.T) {
	old := settle
	settle = 0
	t.Cleanup(func() { settle = old })
	f := newFixture(t)
	f.addSession("", "main")
	m := newRoot(t, f)
	open(t, m, "sessions")
	drive(t, m, tea.BlurMsg{})
	f.docker.State.Screens = map[string]string{"main": "thinking"}
	drive(t, m, pollMsg{m.pollGen})
	sec, ok := m.sections[1].(*sessions)
	if !ok {
		t.Fatal("section 2 is not sessions")
	}
	_, cmd := m.Update(snapshotMsg{infos: sec.infos, screens: map[string][]string{"default/main": {"thinking"}}, at: time.Now()})
	var rang bool
	for _, msg := range collect(cmd) {
		rang = rang || typeNameOf(msg) == "tea.RawMsg"
	}
	if !rang {
		t.Error("no bell")
	}
	if len(m.sup.waiting()) != 1 {
		t.Error("a blurred window counted as the user looking")
	}
}

func TestDrawingNeverReadsTheDisk(t *testing.T) {
	f := newFixture(t)
	f.addSkill("alpha", "# Alpha\nthe body\n")
	proj := filepath.Join(f.userHome, "proj")
	writeFile(t, filepath.Join(proj, "main.go"), "package main\n")
	if _, err := f.prof.Workspaces.Add(proj, "proj", true); err != nil {
		t.Fatal(err)
	}
	m := newRoot(t, f)
	for _, c := range []struct{ section, path string }{
		{"skills", filepath.Join(f.userHome, ".agents", "skills", "alpha", "SKILL.md")},
		{"workspaces", proj},
	} {
		open(t, m, c.section)
		before := screen(m)
		if err := os.Chmod(c.path, 0); err != nil {
			t.Fatal(err)
		}
		after := screen(m)
		os.Chmod(c.path, 0o755)
		if before != after {
			t.Errorf("%s: the drawing changed when the file could not be read", c.section)
		}
		if strings.Contains(before, "loading") {
			t.Errorf("%s: the detail never loaded:\n%s", c.section, before)
		}
	}
}

func TestPollsNeverOverlapAndAnOldTimerIsDropped(t *testing.T) {
	m := NewRoot(newFixture(t).prof)
	if m.poll() == nil {
		t.Fatal("the first poll did not start")
	}
	if m.poll() != nil {
		t.Error("a second poll started while the first was on its way")
	}
	gen := m.pollGen
	next, _ := m.Update(snapshotMsg{at: time.Now()})
	m, ok := next.(Root)
	if !ok {
		t.Fatal("Update returned another model")
	}
	if _, cmd := m.Update(pollMsg{gen - 1}); cmd != nil && slices.ContainsFunc(collect(cmd), func(msg tea.Msg) bool { _, ok := msg.(snapshotMsg); return ok }) {
		t.Error("a timer from an older generation polled")
	}
	if _, cmd := m.Update(pollMsg{gen}); !slices.ContainsFunc(collect(cmd), func(msg tea.Msg) bool { _, ok := msg.(snapshotMsg); return ok }) {
		t.Error("the current timer did not poll")
	}
}

func TestFramesRunOnlyWhileAScreenIsOnShowAndTheWindowHasTheFocus(t *testing.T) {
	f := newFixture(t)
	f.addSession("", "main")
	m := newRoot(t, f)
	if m.framing {
		t.Error("frames run on home")
	}
	open(t, m, "sessions")
	if !m.framing {
		t.Fatal("no frames with a session screen on show")
	}
	drive(t, m, tea.BlurMsg{}, frameMsg{})
	if m.framing {
		t.Error("frames went on in a blurred window")
	}
	drive(t, m, tea.FocusMsg{})
	if !m.framing {
		t.Error("frames did not come back with the focus")
	}
	send(t, m, "1")
	drive(t, m, frameMsg{})
	if m.framing {
		t.Error("frames went on after leaving sessions")
	}
}

func TestTheFilterMergesAWheelBurstIntoOneTurn(t *testing.T) {
	now := time.Unix(0, 0)
	f := &Filter{now: func() time.Time { return now }}
	down := tea.MouseWheelMsg{Button: tea.MouseWheelDown}
	if w, ok := f.Filter(nil, down).(wheelMsg); !ok || w.Delta != 1 {
		t.Fatalf("the first turn: %v", w)
	}
	for range 4 {
		if f.Filter(nil, down) != nil {
			t.Fatal("a turn inside the frame got through")
		}
	}
	now = now.Add(wheelInterval)
	if w, _ := f.Filter(nil, down).(wheelMsg); w.Delta != 5 {
		t.Errorf("merged %d turns, want 5", w.Delta)
	}
	if f.Filter(nil, down) != nil {
		t.Fatal("a turn inside the frame got through")
	}
	now = now.Add(wheelInterval)
	if w, _ := f.Filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelUp}).(wheelMsg); w.Delta != -1 {
		t.Errorf("turning back kept the old total: %d", w.Delta)
	}
	if k := (tea.KeyPressMsg{Code: 'j'}); f.Filter(nil, k) != k {
		t.Error("a key was changed")
	}
}

func TestAMergedTurnMovesTheCursorByItsSize(t *testing.T) {
	p := newPicker("A")
	var rows []pickerRow
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		rows = append(rows, pickerRow{Key: k, Cells: []string{k}})
	}
	p.SetRows(rows)
	p.SetSize(20, 10)
	p.Update(wheelMsg{Delta: 3})
	if r, _ := p.Selected(); r.Key != "d" {
		t.Errorf("selected %q", r.Key)
	}
}

func TestANoticeStaysUntilItsTimeIsUp(t *testing.T) {
	m := newRoot(t, newFixture(t))
	m.show("saved", noticeOK)
	seq := m.noticeSeq
	send(t, m, "j", "k")
	if !strings.Contains(screen(m), "saved") {
		t.Fatal("a key cleared the notice")
	}
	m.show("saved again", noticeOK)
	drive(t, m, clearNoticeMsg{seq})
	if !strings.Contains(screen(m), "saved again") {
		t.Error("the old notice's timer cleared the new one")
	}
	drive(t, m, clearNoticeMsg{m.noticeSeq})
	if strings.Contains(screen(m), "saved") {
		t.Error("the notice outlived its time")
	}
}

func TestAMultiLineNoticeKeepsEveryLineOnTheBottomLine(t *testing.T) {
	m := newRoot(t, newFixture(t))
	m.show("docker run: failed\r\nError: \x1b[31mport\x1b[0m\tin use\n", noticeErr)
	lines := strings.Split(screen(m), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, "docker run: failed Error: port in use") || strings.ContainsAny(last, "\r\t") {
		t.Errorf("bottom line %q", last)
	}
}

func TestQuestionMarkShowsEveryKeyAndTheScreenStillFits(t *testing.T) {
	m := newRoot(t, newFixture(t))
	send(t, m, "?")
	if out := screen(m); !strings.Contains(out, "open a section") || !strings.Contains(out, "next waiting session") {
		t.Errorf("no full help:\n%s", out)
	}
	for _, size := range sizes {
		resize(t, m, size[0], size[1])
		for i := range m.sections {
			drive(t, m, key(string(rune('1'+i))))
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != size[1] {
				t.Errorf("%v %s: %d lines", size, m.sections[i].Name(), len(lines))
			}
			for n, l := range lines {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Errorf("%v %s: line %d is %d wide", size, m.sections[i].Name(), n, w)
				}
			}
		}
	}
	send(t, m, "?")
	if strings.Contains(screen(m), "open a section") {
		t.Error("? did not hide the full help")
	}
}

func TestAConfirmationIsADialogInTheMiddle(t *testing.T) {
	m := newRoot(t, newFixture(t))
	send(t, m, "l", "x")
	lines := strings.Split(screen(m), "\n")
	at := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Stop the container?") })
	if at < len(lines)/4 || at > len(lines)*3/4 {
		t.Errorf("the question is on line %d of %d:\n%s", at, len(lines), strings.Join(lines, "\n"))
	}
	if len(lines) != 30 {
		t.Errorf("%d lines", len(lines))
	}
}

func TestTheTailOfADoubleClickDoesNotActTwice(t *testing.T) {
	f := newFixture(t)
	f.addSession("", "main")
	m := newRoot(t, f)
	open(t, m, "sessions")
	m.View()
	next, cmd := m.Update(click(mainX(m), 2))
	root, ok := next.(Root)
	if !ok {
		t.Fatal("Update returned another model")
	}
	*m = root
	if cmd == nil {
		t.Fatal("the first click did nothing")
	}
	if _, cmd := m.Update(click(mainX(m), 2)); cmd != nil && slices.ContainsFunc(collect(cmd), func(msg tea.Msg) bool { k, ok := msg.(tea.KeyPressMsg); return ok && k.Code == tea.KeyEnter }) {
		t.Error("a second click on the same cell acted again")
	}
}
