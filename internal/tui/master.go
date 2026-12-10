package tui

import (
	"fmt"
	"strconv"

	bkey "charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/theme"
)

// master is the layout most sections share: a table above and, if the section
// has one, a scrollable detail pane below. Focus picks which of the two gets
// the keys: the table moves its cursor, the detail scrolls.
type master struct {
	focus
	pick *picker
	det  *detail // nil for a section with a single pane
	h    int     // the height View last drew, to tell which pane a row belongs to
	// split divides a height between the list and the detail; splitHeight by default.
	split func(h int) (top, bottom int)

	// load, when set, prepares the detail text of a row: it runs on the
	// interface's thread, reads the section's state, and returns the slow part
	// (files, highlighting) to run off it. Bodies are kept by row key, so
	// drawing never waits for the disk.
	load   func(key string) func() string
	bodies map[string]string
	asked  map[string]bool
	gen    int
}

// detailMsg is a detail text that finished loading.
type detailMsg struct {
	owner *master
	gen   int
	key   string
	body  string
}

// Invalidate marks every loaded body as old after the data reloads. Old bodies
// stay on screen until the new ones arrive, so nothing flashes.
func (m *master) Invalidate() {
	m.gen++
	clear(m.asked)
}

// Prefetch loads the detail of the selected row and of the rows either side
// of it, so moving the cursor finds its text ready.
func (m *master) Prefetch() tea.Cmd {
	if m.load == nil {
		return nil
	}
	if m.asked == nil {
		m.asked, m.bodies = map[string]bool{}, map[string]string{}
	}
	cur := m.pick.table.Cursor()
	var cmds []tea.Cmd
	for _, i := range []int{cur, cur + 1, cur - 1} {
		if i < 0 || i >= len(m.pick.shown) {
			continue
		}
		key := m.pick.shown[i].Key
		if m.asked[key] {
			continue
		}
		m.asked[key] = true
		work, gen := m.load(key), m.gen
		cmds = append(cmds, func() tea.Msg { return detailMsg{m, gen, key, work()} })
	}
	return tea.Batch(cmds...)
}

// take keeps a loaded body unless the data has reloaded since it was asked for.
func (m *master) take(msg detailMsg) {
	if msg.gen == m.gen {
		m.bodies[msg.key] = msg.body
	}
}

// Body is the loaded detail text of the selected row, or "" until it loads.
func (m *master) Body() string {
	r, ok := m.pick.Selected()
	if !ok {
		return ""
	}
	if b, ok := m.bodies[r.Key]; ok {
		return b
	}
	return theme.Dim.Render("loading…")
}

func newMaster(withDetail bool, cols ...string) *master {
	m := &master{pick: newPicker(cols...), split: splitHeight}
	if withDetail {
		m.det = newDetail()
	}
	return m
}

// Capturing is true while the filter has the keyboard.
func (m *master) Capturing() bool { return m.pick.Capturing() }

// Panes is 2 while the detail pane is drawn, else 1. With no rows a section
// shows a message in place of both.
func (m *master) Panes() int {
	if m.det == nil || m.pick.Total() == 0 {
		return 1
	}
	return 2
}

// PaneAt is the pane drawn y rows down: the list above the split, the detail below.
func (m *master) PaneAt(y int) int {
	if m.Panes() == 2 {
		if top, _ := m.split(m.h); y >= top {
			return 1
		}
	}
	return 0
}

// enterKey is what clicking the selected row sends: the same as pressing enter.
func enterKey() tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} }

// mouse handles a click or wheel turn at section-relative coordinates. The
// wheel acts on the pane under the pointer, whichever has the focus. A click
// selects a row; clicking the selected row again does what enter does.
func (m *master) mouse(msg tea.MouseMsg) tea.Cmd {
	at := msg.Mouse()
	if _, ok := wheelOf(msg); ok {
		if m.PaneAt(at.Y) == 1 {
			return m.det.Update(msg)
		}
		return m.pick.Update(msg)
	}
	switch msg.(type) {
	case tea.MouseClickMsg:
		if at.Button == tea.MouseLeft && m.PaneAt(at.Y) == 0 {
			if again, ok := m.pick.Click(at.Y - 1); ok && again { // -1: the pane's border
				return enterKey
			}
		}
	}
	return nil
}

// focusIndex is the focused pane, or -1.
func (m *master) focusIndex() int { return int(m.focus) }

// detailFocused is true when the detail pane has the keyboard and is drawn.
func (m *master) detailFocused() bool { return m.on(1) && m.Panes() == 2 }

// Keys are the bindings that every master adds to the help line.
func (m *master) Keys() []bkey.Binding {
	if m.detailFocused() {
		return []bkey.Binding{binding("j", "↑↓/jk", "scroll"), binding("pgdown", "pgup/pgdn", "page")}
	}
	return m.pick.Keys()
}

// Update sends a key to the focused pane.
func (m *master) Update(msg tea.Msg) tea.Cmd {
	if mm, ok := msg.(tea.MouseMsg); ok {
		return m.mouse(mm)
	}
	if m.detailFocused() {
		return m.det.Update(msg)
	}
	return m.pick.Update(msg)
}

// count is the heading's row count: "12", or "3 of 12" while a filter hides some.
func (m *master) count() string {
	if m.pick.Len() == m.pick.Total() {
		return strconv.Itoa(m.pick.Total())
	}
	return fmt.Sprintf("%d of %d", m.pick.Len(), m.pick.Total())
}

// View draws the panes in w×h cells. body is the detail text for the selected
// row; section code passes it already highlighted.
func (m *master) View(w, h int, listTitle, detTitle, body string) string {
	m.h = h
	if m.det == nil {
		iw, ih := inner(w, h)
		m.pick.SetSize(iw, ih)
		return paneWithBar(listTitle, m.count(), w, h, m.on(0), m.pick.View(), "")
	}
	top, bottom := m.split(h)
	iw, ih := inner(w, top)
	m.pick.SetSize(iw, ih)
	dw, dh := inner(w, bottom)
	m.det.SetSize(dw, dh)
	m.det.Set(body)
	return column(
		paneWithBar(listTitle, m.count(), w, top, m.on(0), m.pick.View(), ""),
		paneWithBar(detTitle, "", w, bottom, m.on(1), m.det.View(), m.det.Bar()),
	)
}
