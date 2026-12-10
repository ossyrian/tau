package tui

import (
	"strconv"

	bkey "charm.land/bubbles/v2/key"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
)

// detail is the lower pane: scrollable text about the selected row. The
// scrolling, soft wrapping and key handling are bubbles' viewport.
type detail struct {
	vp      viewport.Model
	content string // what the viewport shows now; reset only when it changes
	// follow keeps a reader who is at the bottom at the bottom as the text
	// changes, as for a terminal screen. Otherwise the text starts at the top.
	follow bool
}

func newDetail() *detail {
	vp := viewport.New()
	vp.SoftWrap = true
	// Only keys that scroll vertically. h and l move between the menu and the
	// main area, and the letters the sections use (d, b, f, u, space) stay theirs.
	vp.KeyMap = viewport.KeyMap{
		Up:           bkey.NewBinding(bkey.WithKeys("up", "k")),
		Down:         bkey.NewBinding(bkey.WithKeys("down", "j")),
		PageUp:       bkey.NewBinding(bkey.WithKeys("pgup")),
		PageDown:     bkey.NewBinding(bkey.WithKeys("pgdown")),
		HalfPageUp:   bkey.NewBinding(bkey.WithKeys("ctrl+u")),
		HalfPageDown: bkey.NewBinding(bkey.WithKeys("ctrl+d")),
	}
	return &detail{vp: vp}
}

// SetSize fits the viewport to w×h cells.
func (d *detail) SetSize(w, h int) {
	d.vp.SetWidth(w)
	d.vp.SetHeight(h)
}

// Set shows text. The scroll position changes only when the text differs from
// what is already shown, so a refresh does not throw the reader around.
func (d *detail) Set(text string) {
	if text == d.content {
		return
	}
	d.content = text
	atBottom := d.vp.AtBottom()
	d.vp.SetContent(text)
	switch {
	case !d.follow:
		d.vp.GotoTop()
	case atBottom:
		d.vp.GotoBottom()
	}
}

// wheelLines is how far one wheel turn scrolls text, as bubbles' viewport does.
const wheelLines = 3

// Update scrolls on a key or the wheel.
func (d *detail) Update(msg tea.Msg) tea.Cmd {
	if w, ok := wheelOf(msg); ok {
		if w.Delta < 0 {
			d.vp.ScrollUp(-w.Delta * wheelLines)
		} else {
			d.vp.ScrollDown(w.Delta * wheelLines)
		}
		return nil
	}
	var cmd tea.Cmd
	d.vp, cmd = d.vp.Update(msg)
	return cmd
}

// View draws the visible part.
func (d *detail) View() string { return d.vp.View() }

// Scroll reads "42%" for the pane's title, or "" when everything fits.
func (d *detail) Scroll() string {
	if d.vp.TotalLineCount() <= d.vp.Height() {
		return ""
	}
	return strconv.Itoa(int(d.vp.ScrollPercent()*100)) + "%"
}
