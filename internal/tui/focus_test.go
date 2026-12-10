package tui

import (
	"strings"
	"testing"
)

// bigSkills is two skills, so the cursor has somewhere to go, with a long SKILL.md.
func bigSkills(t *testing.T, f *fixture) {
	t.Helper()
	f.addSkill("alpha", strings.Repeat("alpha line\n", 80))
	f.addSkill("beta", "beta body\n")
}

func TestTabMovesThroughTheSectionsPanesAndNeverToTheMenu(t *testing.T) {
	f := newFixture(t)
	bigSkills(t, f)
	m := newRoot(t, f)
	open(t, m, "skills") // focus is on the first pane
	for i, w := range []int{1, 0, 1, 0} {
		send(t, m, "tab")
		if m.focus != w {
			t.Errorf("tab %d: focus %d want %d", i+1, m.focus, w)
		}
	}
	for i, w := range []int{1, 0} {
		send(t, m, "shift+tab")
		if m.focus != w {
			t.Errorf("shift+tab %d: focus %d want %d", i+1, m.focus, w)
		}
	}
}

func TestTabStaysOnTheOnlyPaneOfASingleSectionAndOfAnEmptyOne(t *testing.T) {
	m := newRoot(t, newFixture(t))
	open(t, m, "env") // one pane
	send(t, m, "tab")
	if m.focus != 0 {
		t.Errorf("env: tab went to %d", m.focus)
	}
	m = newRoot(t, newFixture(t))
	open(t, m, "skills") // no rows, so only a message
	send(t, m, "shift+tab")
	if m.focus != 0 {
		t.Errorf("empty skills: shift+tab went to %d", m.focus)
	}
}

func TestTabInTheMenuEntersTheSection(t *testing.T) {
	m := newRoot(t, newFixture(t))
	send(t, m, "tab")
	if m.focus != 0 {
		t.Errorf("tab in the menu: focus %d want 0", m.focus)
	}
}

func TestLReturnsToThePaneHLeftUntilTheSectionChanges(t *testing.T) {
	f := newFixture(t)
	bigSkills(t, f)
	m := newRoot(t, f)
	open(t, m, "skills")
	send(t, m, "tab", "h", "l")
	if m.focus != 1 {
		t.Errorf("h, l from the detail: focus %d want 1", m.focus)
	}
	send(t, m, "h", "k", "j", "l") // another section, then back
	if m.focus != 0 {
		t.Errorf("l after the section changed: focus %d want 0", m.focus)
	}
}

func TestHLMoveBetweenTheMenuAndTheMainArea(t *testing.T) {
	f := newFixture(t)
	bigSkills(t, f)
	m := newRoot(t, f)
	open(t, m, "skills")
	send(t, m, "h")
	if m.focus != -1 {
		t.Fatalf("h: focus %d", m.focus)
	}
	send(t, m, "l")
	if m.focus != 0 {
		t.Errorf("l: focus %d", m.focus)
	}
	send(t, m, "left")
	send(t, m, "right")
	if m.focus != 0 {
		t.Errorf("left, right: focus %d", m.focus)
	}
}

func TestInTheMenuJKAndTheArrowsPickTheSection(t *testing.T) {
	f := newFixture(t)
	m := newRoot(t, f)
	send(t, m, "h")
	start := m.active
	send(t, m, "j")
	if m.active != start+1 {
		t.Errorf("j: section %d want %d", m.active, start+1)
	}
	send(t, m, "down")
	send(t, m, "k")
	send(t, m, "up")
	if m.active != start {
		t.Errorf("down k up: section %d want %d", m.active, start)
	}
	before := f.state()
	send(t, m, "x") // a section command does nothing in the menu
	if f.state() != before {
		t.Error("a section key reached the section")
	}
}

func TestJKMoveTheCursorOrScrollTheDetailByFocus(t *testing.T) {
	f := newFixture(t)
	bigSkills(t, f)
	m := newRoot(t, f)
	open(t, m, "skills")
	sec := m.sections[m.active].(*skillsSection)
	m.View() // the viewport is sized and filled when drawn, as it is before every key in a real run
	send(t, m, "j")
	if sec.list.pick.Cursor() != 1 {
		t.Fatalf("j did not move the cursor: %d", sec.list.pick.Cursor())
	}
	send(t, m, "k")
	m.View()
	send(t, m, "tab", "j", "j", "j")
	if y := sec.list.det.vp.YOffset(); y != 3 {
		t.Errorf("detail offset %d want 3", y)
	}
	if c := sec.list.pick.Cursor(); c != 0 {
		t.Errorf("scrolling moved the table cursor to %d", c)
	}
	m.View()
	send(t, m, "k")
	if y := sec.list.det.vp.YOffset(); y != 2 {
		t.Errorf("detail offset %d want 2 after k", y)
	}
}

func TestMovingTheFocusRedrawsTheBorders(t *testing.T) {
	f := newFixture(t)
	bigSkills(t, f)
	m := newRoot(t, f)
	open(t, m, "skills")
	seen := map[string]bool{m.View().Content: true}
	for _, k := range []string{"tab", "h"} { // detail, then menu
		send(t, m, k)
		seen[m.View().Content] = true
	}
	if len(seen) != 3 {
		t.Errorf("%d distinct screens for 3 focus positions", len(seen))
	}
}

func TestKillingASessionMovedOffKSoJCanMoveDown(t *testing.T) {
	f := newFixture(t)
	f.addSession("", "main")
	m := newRoot(t, f)
	open(t, m, "sessions")
	send(t, m, "d")
	if m.prompt == nil {
		t.Error("d did not ask to kill the session")
	}
}

func TestTheMenuHasTheFocusAtStartSoNavigationNeedsNoTab(t *testing.T) {
	m := newRoot(t, newFixture(t))
	if m.focus != -1 {
		t.Fatalf("focus %d at start, want the menu (-1)", m.focus)
	}
	send(t, m, "j")
	if got := m.sections[m.active].Name(); got != "sessions" {
		t.Errorf("j did not pick the next section: on %q", got)
	}
	send(t, m, "up")
	if got := m.sections[m.active].Name(); got != "home" {
		t.Errorf("up did not pick the previous section: on %q", got)
	}
}

func TestShiftSHidesTheSidebarAndKeysCannotFocusItUntilItIsBack(t *testing.T) {
	f := newFixture(t)
	bigSkills(t, f)
	m := newRoot(t, f)
	send(t, m, "S")
	if m.focus != 0 {
		t.Errorf("S in the menu: focus %d want the section's first pane", m.focus)
	}
	if strings.Contains(screen(m), "workspaces") {
		t.Errorf("S left the menu on screen:\n%s", screen(m))
	}
	open(t, m, "skills")
	for _, k := range []string{"h", "left", "shift+tab", "tab", "shift+tab"} {
		send(t, m, k)
		if m.focus < 0 {
			t.Errorf("%s moved the focus to the hidden menu", k)
		}
	}
	send(t, m, "S", "h")
	if m.focus != -1 || !strings.Contains(screen(m), "workspaces") {
		t.Errorf("S again: focus %d, want the menu back and h to reach it:\n%s", m.focus, screen(m))
	}
}
