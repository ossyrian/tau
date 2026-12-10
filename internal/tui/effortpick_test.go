package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func pickEffort(t *testing.T, m EffortPicker, keys ...string) EffortChoice {
	t.Helper()
	for _, k := range keys {
		next, _ := m.Update(key(k))
		picked, ok := next.(EffortPicker)
		if !ok {
			t.Fatalf("Update returned %T", next)
		}
		m = picked
	}
	return m.Choice()
}

func TestTheEffortPickerOffersMatchesThenANewEffort(t *testing.T) {
	m := NewEffortPicker("svx", []string{"svc", "svc-old"})
	out := m.View().Content
	for _, want := range []string{"no effort svx", "svc", "svc-old", "+ create effort svx"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q:\n%s", want, out)
		}
	}
	if got := pickEffort(t, m, "enter"); got != (EffortChoice{Name: "svc"}) {
		t.Errorf("enter on the best match: %+v", got)
	}
	if got := pickEffort(t, m, "j", "j", "enter"); got != (EffortChoice{Name: "svx", New: true}) {
		t.Errorf("enter on the last row: %+v", got)
	}
	if got := pickEffort(t, m, "j", "esc"); got != (EffortChoice{}) {
		t.Errorf("esc: %+v", got)
	}
}

func TestTheEffortPickerOffersNoNewEffortWithAnInvalidName(t *testing.T) {
	m := NewEffortPicker("Bad Name", nil)
	if strings.Contains(m.View().Content, "create effort") {
		t.Error("offered to create an effort with an invalid name")
	}
	if got := pickEffort(t, m, "enter"); got != (EffortChoice{}) {
		t.Errorf("enter with nothing to pick: %+v", got)
	}
}

func TestTheEffortPickerFitsTheTerminal(t *testing.T) {
	m := NewEffortPicker("svx", []string{"svc"})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 30, Height: 10})
	picked, ok := next.(EffortPicker)
	if !ok {
		t.Fatalf("Update returned %T", next)
	}
	for _, l := range strings.Split(picked.View().Content, "\n") {
		if w := ansi.StringWidth(l); w > 30 {
			t.Errorf("a line is %d wide: %q", w, l)
		}
	}
}
