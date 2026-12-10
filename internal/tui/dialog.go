package tui

import (
	"strings"

	bkey "charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"github.com/ossyrian/tau/internal/theme"
)

// dialog is a question drawn in a box over the middle of a screen: a title
// with a ╱ rule, a body, and the keys that answer it. Every question the
// interface asks is one: a confirmation, a text to type or a choice. Its
// keys are the ones the help line shows while it is open.
type dialog struct {
	title string
	body  string
	keys  []bkey.Binding
	// danger draws a question about losing something in red.
	danger bool
}

// dialogInner is the width of a dialog's body on a screen w cells wide.
func dialogInner(w int) int { return dialogWidth(w) - 6 }

func dialogWidth(w int) int { return max(min(60, w-4), 20) }

// over draws d over the middle of screen, which is w×h cells.
func (d dialog) over(screen string, w, h int) string {
	width := dialogWidth(w)
	edge := theme.Accent
	if d.danger {
		edge = theme.Err
	}
	inner := width - 6
	title := edge.Bold(true).Render(d.title) + " " + edge.Faint(true).Render(strings.Repeat("╱", max(inner-lipgloss.Width(d.title)-1, 0)))
	keys := make([]string, len(d.keys))
	for i, k := range d.keys {
		keys[i] = strings.TrimSpace(k.Help().Key + " " + theme.Dim.Render(k.Help().Desc))
	}
	body := title + "\n\n" + lipgloss.NewStyle().Width(inner).Render(d.body) + "\n\n" + strings.Join(keys, theme.Border.Render(" · "))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(edge.GetForeground()).
		Padding(1, 2).Width(width).Render(body)
	x, y := (w-lipgloss.Width(box))/2, (h-lipgloss.Height(box))/2
	return overlay(screen, box, max(x, 0), max(y, 0), w, h)
}

// overlay draws box over screen with its top left corner at x, y, and pads
// the result to w×h cells. The compositor drops trailing blank cells, and a
// narrower frame shifts the frame around it.
func overlay(screen, box string, x, y, w, h int) string {
	out := lipgloss.NewCompositor(lipgloss.NewLayer(screen), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
	return lipgloss.Place(w, h, lipgloss.Left, lipgloss.Top, out)
}

// menu sizes p to show its rows in a dialog on a screen w cells wide, and
// draws it.
func menu(p *picker, w int) string {
	p.SetSize(dialogInner(w), min(p.Total()+1, 10))
	return p.View()
}
