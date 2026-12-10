package tui

import (
	"strings"

	bkey "charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// detail is the lower pane: scrollable text about the selected row. The
// scrolling and key handling are bubbles' viewport. The detail wraps the text
// at spaces itself, because the viewport's soft wrap cuts words in two.
type detail struct {
	vp      viewport.Model
	content string // what the viewport shows now; reset only when it changes
	// follow keeps a reader who is at the bottom at the bottom as the text
	// changes, as for a terminal screen. Otherwise the text starts at the top.
	follow bool
}

func newDetail() *detail {
	vp := viewport.New()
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

// SetSize fits the viewport to w×h cells. A new width wraps the text again.
func (d *detail) SetSize(w, h int) {
	d.vp.SetHeight(h)
	if w == d.vp.Width() {
		return
	}
	d.vp.SetWidth(w)
	y := d.vp.YOffset()
	d.vp.SetContent(d.wrapped())
	d.vp.SetYOffset(y)
}

// wrapped is the text cut into lines that fit the width, at spaces where it
// can. Tabs become spaces first, so the width counts them.
func (d *detail) wrapped() string {
	return ansi.Wrap(strings.ReplaceAll(d.content, "\t", "    "), max(d.vp.Width(), 1), "")
}

// Set shows text. The scroll position changes only when the text differs from
// what is already shown, so a refresh does not throw the reader around.
func (d *detail) Set(text string) {
	if text == d.content {
		return
	}
	d.content = text
	atBottom := d.vp.AtBottom()
	d.vp.SetContent(d.wrapped())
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

// Bar is the scrollbar for the pane's right margin, or "" when everything fits.
func (d *detail) Bar() string {
	return scrollbar(d.vp.Height(), d.vp.TotalLineCount(), d.vp.Height(), d.vp.YOffset())
}
