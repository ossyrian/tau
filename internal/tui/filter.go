package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
)

// wheelInterval is about one 60 Hz frame. A trackpad sends dozens of wheel
// events a second; drawing each one queues work ahead of the next key press.
const wheelInterval = 16 * time.Millisecond

// wheelMsg is one or more wheel turns in the same direction, merged. Delta is
// positive downwards. It is a tea.MouseMsg, so it is routed like any other.
type wheelMsg struct {
	at    tea.Mouse
	Delta int
}

// Mouse is where the last merged turn happened.
func (w wheelMsg) Mouse() tea.Mouse { return w.at }

// String reads "wheel +3".
func (w wheelMsg) String() string { return fmt.Sprintf("wheel %+d", w.Delta) }

// wheelOf reads a wheel turn in either form: merged by the filter, or one raw
// event as a test or an unfiltered program sends it.
func wheelOf(msg tea.Msg) (wheelMsg, bool) {
	switch m := msg.(type) {
	case wheelMsg:
		return m, true
	case tea.MouseWheelMsg:
		switch m.Button {
		case tea.MouseWheelUp:
			return wheelMsg{tea.Mouse(m), -1}, true
		case tea.MouseWheelDown:
			return wheelMsg{tea.Mouse(m), 1}, true
		}
	}
	return wheelMsg{}, false
}

// Filter merges wheel events before they reach the interface. Pass its Filter
// method to tea.WithFilter.
type Filter struct {
	now   func() time.Time
	last  time.Time
	delta int
}

// NewFilter starts with nothing merged.
func NewFilter() *Filter { return &Filter{now: time.Now} }

// Filter adds a vertical wheel turn to the running total and lets it through
// at most once per wheelInterval. A turn the other way starts a new total.
func (f *Filter) Filter(_ tea.Model, msg tea.Msg) tea.Msg {
	w, ok := msg.(tea.MouseWheelMsg)
	if !ok {
		return msg
	}
	turn, vertical := wheelOf(w)
	if !vertical {
		return msg
	}
	if (f.delta < 0) != (turn.Delta < 0) {
		f.delta = 0
	}
	f.delta += turn.Delta
	at := f.now()
	if !f.last.IsZero() && at.Sub(f.last) < wheelInterval {
		return nil
	}
	f.last, turn.Delta, f.delta = at, f.delta, 0
	return turn
}
