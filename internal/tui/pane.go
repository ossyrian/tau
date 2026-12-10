package tui

import (
	"fmt"
	"strings"

	bkey "charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/ossyrian/tau/internal/theme"
)

// pane draws a region of exactly w×h cells in crush's borderless style: a
// heading rule on the first line, then body with a margin of one cell either
// side. Focus shows in the heading, which takes the accent colour.
func pane(title string, w, h int, active bool, body string) string {
	return paneWithBar(title, "", w, h, active, body, "")
}

// paneWithBar is pane with info at the right end of the heading and a
// scrollbar, one character per body line, in the right margin.
func paneWithBar(title, info string, w, h int, active bool, body, bar string) string {
	iw, ih := inner(w, h)
	text := lipgloss.NewStyle().Width(iw).Height(ih).MaxWidth(iw).MaxHeight(ih).Render(body)
	right := strings.Repeat(" \n", ih-1) + " "
	if bar != "" {
		right = bar
	}
	block := lipgloss.JoinHorizontal(lipgloss.Top, strings.Repeat(" \n", ih-1)+" ", text, right)
	return lipgloss.NewStyle().MaxWidth(w).MaxHeight(h).Render(heading(title, info, w, active) + "\n" + block)
}

// rule is a heading without a title: a line exactly w cells wide, in the
// accent colour while its region has the focus.
func rule(w int, active bool) string {
	line := theme.Border
	if active {
		line = theme.Accent
	}
	return " " + line.Render(strings.Repeat("─", max(w-2, 0))) + " "
}

// heading is a rule exactly w cells wide: " title ──── info ". The title of
// the focused region is bold in the accent colour; the rest are faint.
func heading(title, info string, w int, active bool) string {
	title = ansi.Truncate(title, max(w-4, 1), "…")
	style, line := theme.Dim, theme.Border
	if active {
		style, line = theme.Accent.Bold(true), theme.Accent
	}
	if info != "" {
		info = " " + info
	}
	fill := w - 1 - ansi.StringWidth(title) - 1 - ansi.StringWidth(info) - 1
	if fill < 1 {
		return ansi.Truncate(" "+style.Render(title), w, "") + strings.Repeat(" ", max(w-1-ansi.StringWidth(title), 0))
	}
	return " " + style.Render(title) + " " + line.Render(strings.Repeat("─", fill)) + theme.Dim.Render(info) + " "
}

// scrollbar is a column of height characters: a thick thumb where the visible
// part of the content sits, on a thin track. It is "" when everything fits.
func scrollbar(height, total, visible, offset int) string {
	if height <= 0 || total <= visible {
		return ""
	}
	thumb := max(1, height*visible/total)
	var pos int
	if track, maxOff := height-thumb, total-visible; track > 0 && maxOff > 0 {
		pos = min(track, offset*track/maxOff)
	}
	lines := make([]string, height)
	for i := range lines {
		if i >= pos && i < pos+thumb {
			lines[i] = theme.Accent.Render("┃")
		} else {
			lines[i] = theme.Border.Render("│")
		}
	}
	return strings.Join(lines, "\n")
}

// focus says which of a section's panes has the keyboard: 0 the first (the
// list), 1 the second (the detail), -1 neither because the menu has it. A
// section embeds it, or hands Focus on to the masters it draws.
type focus int

// Focus is set by the root whenever the focused pane changes.
func (f *focus) Focus(pane int) { *f = focus(pane) }

// on reports whether pane has the keyboard.
func (f focus) on(pane int) bool { return int(f) == pane }

// inner is the room for the body of a pane of w×h cells: the heading takes a
// line, the margins a column either side.
func inner(w, h int) (int, int) { return max(w-2, 1), max(h-1, 1) }

// Sizes of the screen's regions. Everything is derived from the terminal size,
// so the panes grow and shrink with it.
const (
	minWidth  = 60
	minHeight = 12
)

func tooSmall(w, h int) bool { return w < minWidth || h < minHeight }

// tooSmallView is what a screen shows in a terminal below the minimum size.
func tooSmallView(w, h int) string {
	msg := fmt.Sprintf("terminal too small: tau needs %d×%d, this is %d×%d", minWidth, minHeight, w, h)
	return lipgloss.NewStyle().Width(max(w, 1)).Render(msg)
}

// sidebarWidth is a fifth of the screen, within bounds.
func sidebarWidth(w int) int { return min(max(w/5, 16), 28) }

// splitHeight divides h rows between a list pane on top and a detail pane
// below: two fifths and three fifths, each at least 5 rows.
func splitHeight(h int) (top, bottom int) {
	top = min(max(h*2/5, 5), max(h-5, 5))
	return top, max(h-top, 3)
}

// column places panes one above the other.
func column(panes ...string) string { return lipgloss.JoinVertical(lipgloss.Left, panes...) }

// row places panes side by side.
func row(panes ...string) string { return lipgloss.JoinHorizontal(lipgloss.Top, panes...) }

func binding(k, help, desc string) bkey.Binding {
	return bkey.NewBinding(bkey.WithKeys(k), bkey.WithHelp(help, desc))
}

// stateMessage is what a section shows in place of its data: the error, or
// "loading…" until the first load ends. It is "" when the data can be drawn.
func stateMessage(err error, loaded bool) string {
	switch {
	case err != nil:
		return err.Error()
	case !loaded:
		return "loading…"
	}
	return ""
}

// messagePane is a single pane holding text, for errors and empty states.
func messagePane(title string, w, h int, active bool, text string) string {
	iw, _ := inner(w, h)
	return pane(title, w, h, active, lipgloss.NewStyle().Width(iw).Foreground(theme.Dim.GetForeground()).Faint(true).Render(text))
}

// varsPane draws a variable table, or empty when there is no variable and
// empty is set. While a variable is being edited, its input is a dialog
// over the pane.
func varsPane(title string, w, h int, e *varEditor, empty string) string {
	iw, ih := inner(w, h)
	e.pick.SetSize(iw, ih)
	table := pane(title, w, h, e.on(0) && e.step == varBrowse, e.pick.View())
	if empty != "" && e.pick.Total() == 0 {
		table = messagePane(title, w, h, e.on(0) && e.step == varBrowse, empty)
	}
	if e.step == varBrowse {
		return table
	}
	e.name.SetWidth(dialogInner(w) - 2)
	e.value.SetWidth(dialogInner(w) - 2)
	pt, pb := e.prompt()
	return dialog{title: pt, body: pb, keys: e.Keys()}.over(table, w, h)
}

// splitThirds divides h rows between a list pane on top and a detail pane
// below: one third and two thirds, each at least 5 rows.
func splitThirds(h int) (top, bottom int) {
	top = min(max(h/3, 5), max(h-5, 5))
	return top, max(h-top, 3)
}
