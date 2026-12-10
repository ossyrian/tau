package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/session"
)

func init() { echoDelay = 0 }

// openSessionPane opens the sessions section with the screen pane focused, in
// normal mode.
func openSessionPane(t *testing.T, f *fakeAPI) *Root {
	t.Helper()
	f.sessions = []session.Info{
		{Profile: "default", Name: "main", Kind: "session"},
		{Profile: "work", Name: "other", Kind: "session"},
	}
	f.screens = map[string][]string{"default/main": {"\x1b[31mred text\x1b[0m"}}
	f.preview = f.screens
	m := newRoot(t, f)
	open(t, m, "sessions")
	send(t, m, "l", "tab") // into the list, then the screen pane
	m.View()
	return m
}

func sent(f *fakeAPI) []string {
	var out []string
	for _, c := range f.did() {
		if strings.HasPrefix(c, "send:") {
			out = append(out, c)
		}
	}
	return out
}

func TestSessionPreviewKeepsTheSessionsColours(t *testing.T) {
	m := openSessionPane(t, newFake(t))
	if out := m.View().Content; !strings.Contains(out, "\x1b[31mred text") {
		t.Errorf("the session's red was lost: %q", out)
	}
}

func TestSessionPaneTakesTwoThirdsOfTheHeight(t *testing.T) {
	for h := 12; h < 80; h++ {
		top, bottom := splitThirds(h)
		if top+bottom != h || top < 5 || bottom < 3 {
			t.Fatalf("h=%d: %d+%d", h, top, bottom)
		}
		if h >= 24 && bottom < 2*top-1 {
			t.Errorf("h=%d: list %d, session %d is not about 1:2", h, top, bottom)
		}
	}
}

func TestInsertModeSendsEveryKeyToTheSession(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "ctrl+i", "l", "s", "q", "1", "space", "enter")
	want := []string{
		`send:default/main:"l"/""`, `send:default/main:"s"/""`, `send:default/main:"q"/""`,
		`send:default/main:"1"/""`, `send:default/main:" "/""`, `send:default/main:""/"Enter"`,
	}
	got := sent(f)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent %v", got)
	}
	if m.focus != 1 {
		t.Errorf("the focus left the session pane: %d", m.focus)
	}
}

func TestTypingShowsTheScreenTheSessionDrew(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	f.screens["default/main"] = []string{"$ \x1b[32mls\x1b[0m"}
	send(t, m, "ctrl+i", "l")
	if out := m.View().Content; !strings.Contains(out, "\x1b[32mls") {
		t.Errorf("screen not refreshed after typing: %q", out)
	}
}

func TestNormalModeNavigatesAndTypesNothing(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "j", "k", "down", "up", "x")
	if got := sent(f); len(got) != 0 {
		t.Errorf("typed in normal mode: %v", got)
	}
	send(t, m, "h")
	if m.focus != -1 {
		t.Errorf("h did not move to the menu: focus %d", m.focus)
	}
}

func TestCtrlNLeavesInsertModeAndNavigationWorksAgain(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "ctrl+i", "a", "ctrl+n", "h")
	if got := sent(f); len(got) != 1 {
		t.Errorf("sent %v, want only the a", got)
	}
	if m.focus != -1 {
		t.Errorf("h after ctrl+n did not move to the menu: focus %d", m.focus)
	}
}

func TestInsertModeTakesTabAndCtrlCToo(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "ctrl+i", "tab", "ctrl+c")
	got := sent(f)
	if len(got) != 2 || !strings.HasSuffix(got[0], `""/"Tab"`) || !strings.HasSuffix(got[1], `""/"C-c"`) {
		t.Errorf("sent %v", got)
	}
	if m.focus != 1 {
		t.Errorf("focus %d", m.focus)
	}
}

func TestInsertModeEndsWhenTheFocusLeavesTheScreenPane(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "ctrl+i", "tab") // tab is typed into the session; use the mouse's route instead
	m.sections[m.active].Focus(0)
	m.sections[m.active].Focus(1)
	if isTyping(m.sections[m.active]) {
		t.Error("insert mode survived leaving the screen pane")
	}
}

func TestCtrlIDoesNothingOutsideTheScreenPane(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "tab", "tab") // the list
	send(t, m, "ctrl+i", "a")
	if isTyping(m.sections[m.active]) || len(sent(f)) != 0 {
		t.Errorf("insert mode in the list: %v", sent(f))
	}
}

func TestTheScreenPaneRefreshesOnEveryFrame(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	f.screens["default/main"] = []string{"new output"}
	drive(t, m, frameMsg{})
	if out := screen(m); !strings.Contains(out, "new output") {
		t.Errorf("no refresh on a frame:\n%s", out)
	}
}

func TestFramesDoNotPileUpWhileAReadIsOnItsWay(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	sec := m.sections[m.active].(*sessions)
	if cmd := sec.Update(frameMsg{}); cmd == nil {
		t.Fatal("the first frame started no read")
	}
	if cmd := sec.Update(frameMsg{}); cmd != nil {
		t.Error("a second frame started another read")
	}
}

func TestKeysInTheListAreNotTypedIntoTheSession(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "tab", "tab") // back to the list
	send(t, m, "ctrl+i", "j", "k")
	if len(sent(f)) != 0 {
		t.Errorf("typed from the list: %v", sent(f))
	}
}

func TestTypingGoesToTheSessionItWasTypedInto(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "ctrl+i", "a", "ctrl+n")
	send(t, m, "tab", "tab", "j", "tab") // select the second session, return to the pane
	send(t, m, "ctrl+i", "b")
	got := sent(f)
	if len(got) != 2 || !strings.Contains(got[0], "default/main") || !strings.Contains(got[1], "work/other") {
		t.Errorf("sent %v", got)
	}
}

func TestPastedTextIsTypedIntoTheSession(t *testing.T) {
	f := newFake(t)
	m := openSessionPane(t, f)
	send(t, m, "ctrl+i")
	drive(t, m, tea.PasteMsg{Content: "hello\nworld"})
	if got := sent(f); len(got) != 1 || got[0] != `send:default/main:"hello\nworld"/""` {
		t.Errorf("sent %v", got)
	}
}

func TestSessionInputNamesKeysTheWayTmuxDoes(t *testing.T) {
	for _, c := range []struct {
		key  tea.Key
		want session.Input
	}{
		{tea.Key{Code: 'a', Text: "a"}, session.Input{Text: "a"}},
		{tea.Key{Code: 'é', Text: "é"}, session.Input{Text: "é"}},
		{tea.Key{Code: tea.KeyEnter}, session.Input{Key: "Enter"}},
		{tea.Key{Code: tea.KeyBackspace}, session.Input{Key: "BSpace"}},
		{tea.Key{Code: tea.KeyUp}, session.Input{Key: "Up"}},
		{tea.Key{Code: tea.KeyPgDown}, session.Input{Key: "NPage"}},
		{tea.Key{Code: 'x', Mod: tea.ModCtrl}, session.Input{Key: "C-x"}},
		{tea.Key{Code: 'b', Mod: tea.ModAlt, Text: "b"}, session.Input{Key: "M-b"}},
		{tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}, session.Input{Key: "S-Tab"}},
		{tea.Key{Code: tea.KeyLeft, Mod: tea.ModCtrl}, session.Input{Key: "C-Left"}},
	} {
		if got, ok := sessionInput(c.key); !ok || got != c.want {
			t.Errorf("%v: got %v %v, want %v", c.key, got, ok, c.want)
		}
	}
	if _, ok := sessionInput(tea.Key{Code: tea.KeyLeftShift}); ok {
		t.Error("a bare modifier was sent")
	}
}
