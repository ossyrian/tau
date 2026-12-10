package tui

import (
	"slices"
	"strings"

	bkey "charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/ossyrian/tau/internal/theme"
	"github.com/sahilm/fuzzy"
)

// pickerRow is one row of a picker.
type pickerRow struct {
	// Key identifies the row across reloads, so the selection stays put.
	Key string
	// Cells are shown, one per column.
	Cells []string
	// Search is what the fuzzy filter matches. Empty means every cell.
	Search string
}

func (r pickerRow) searchText() string {
	if r.Search != "" {
		return r.Search
	}
	return strings.Join(r.Cells, " ")
}

// picker is a table of rows with a fuzzy filter: the one list component every
// section uses. bubbles' table draws the rows in sight, and its text input
// takes the filter. The picker owns the cursor and the scrolling.
type picker struct {
	cols   []string
	table  table.Model
	keys   table.KeyMap
	filter textinput.Model
	typing bool

	all   []pickerRow
	shown []pickerRow
	w, h  int
	// cursor indexes shown; top is the first shown row in sight.
	cursor, top int
	// related, when set, is the key of the row to show in theme.Related while
	// the cursor is on the given row, or "" for none.
	related func(pickerRow) string
}

const (
	cellPad   = 2 // the table pads each cell by one column either side
	minColumn = 4
)

// newPicker makes a picker with the given column titles.
func newPicker(cols ...string) *picker {
	km := table.DefaultKeyMap()
	// The table keeps only the keys that move the cursor; sections use the
	// others (d, space, b, f) for their own commands.
	km.PageUp = bkey.NewBinding(bkey.WithKeys("pgup"))
	km.PageDown = bkey.NewBinding(bkey.WithKeys("pgdown"))
	km.HalfPageUp = bkey.NewBinding(bkey.WithKeys("ctrl+u"))
	km.HalfPageDown = bkey.NewBinding(bkey.WithKeys("ctrl+d"))

	t := table.New(table.WithFocused(true), table.WithStyles(table.Styles{
		Header:   theme.Secondary.Padding(0, 1),
		Cell:     lipgloss.NewStyle().Padding(0, 1),
		Selected: theme.Selected,
	}))
	in := newInput("", 30)
	in.Prompt = "/ "
	p := &picker{cols: cols, table: t, keys: km, filter: in}
	p.layout()
	return p
}

// rowAt returns the index into the shown rows of the row drawn y lines below
// the top of the picker (line 0 is the header).
func (p *picker) rowAt(y int) (int, bool) {
	i := p.top + y - 1
	return i, y >= 1 && y <= p.visible() && i < len(p.shown)
}

// Click moves the cursor to the row y lines below the top and reports whether
// that row was already selected.
func (p *picker) Click(y int) (again, ok bool) {
	i, ok := p.rowAt(y)
	if !ok {
		return false, false
	}
	again = i == p.cursor
	p.SetCursor(i)
	return again, true
}

// Cursor is the index of the selected row among the shown rows.
func (p *picker) Cursor() int { return p.cursor }

// SetCursor puts the cursor on shown row i, or the nearest row, and scrolls
// it into sight.
func (p *picker) SetCursor(i int) {
	p.cursor = max(min(i, len(p.shown)-1), 0)
	p.scroll()
}

// move moves the cursor n rows, down for n > 0.
func (p *picker) move(n int) { p.SetCursor(p.cursor + n) }

// visible is how many rows the table has room for under its header, and
// under them the filter line while a filter is in use.
func (p *picker) visible() int {
	if p.Filtering() {
		return max(p.h-2, 1)
	}
	return max(p.h-1, 1)
}

// scroll brings the cursor into sight with the smallest move and hands the
// table the rows in sight. It leaves no blank line under the last row.
func (p *picker) scroll() {
	n := p.visible()
	if p.cursor < p.top {
		p.top = p.cursor
	}
	if p.cursor >= p.top+n {
		p.top = p.cursor - n + 1
	}
	p.top = max(min(p.top, len(p.shown)-n), 0)
	end := min(p.top+n, len(p.shown))
	var related string
	if r, ok := p.Selected(); ok && p.related != nil {
		related = p.related(r)
	}
	cells := make([]table.Row, 0, end-p.top)
	for _, r := range p.shown[p.top:end] {
		if related == "" || r.Key != related {
			cells = append(cells, r.Cells)
			continue
		}
		styled := make(table.Row, len(r.Cells))
		for i, c := range r.Cells {
			styled[i] = theme.Related.Render(c)
		}
		cells = append(cells, styled)
	}
	p.table.SetRows(cells)
	p.table.SetCursor(p.cursor - p.top)
}

// Capturing is true while the filter has the keyboard.
func (p *picker) Capturing() bool { return p.typing }

// Filtering is true while a filter is typed or applied.
func (p *picker) Filtering() bool { return p.typing || p.filter.Value() != "" }

// Query is the text being matched.
func (p *picker) Query() string { return p.filter.Value() }

// Total is how many rows there are before the filter.
func (p *picker) Total() int { return len(p.all) }

// Len is how many rows pass the filter.
func (p *picker) Len() int { return len(p.shown) }

// Selected returns the row under the cursor.
func (p *picker) Selected() (pickerRow, bool) {
	if p.cursor >= len(p.shown) {
		return pickerRow{}, false
	}
	return p.shown[p.cursor], true
}

// SetRows replaces the rows, keeping the cursor on the same Key. The rows in
// sight stay put unless the selected row moved.
func (p *picker) SetRows(rows []pickerRow) {
	keep := ""
	if r, ok := p.Selected(); ok {
		keep = r.Key
	}
	p.all = rows
	p.apply(keep)
}

// apply filters all into shown and fits the table to them.
func (p *picker) apply(keep string) {
	p.shown = p.all
	if q := p.filter.Value(); q != "" {
		texts := make([]string, len(p.all))
		for i, r := range p.all {
			texts[i] = r.searchText()
		}
		p.shown = nil
		for _, m := range fuzzy.Find(q, texts) {
			p.shown = append(p.shown, p.all[m.Index])
		}
	}
	p.layout()
	p.SetCursor(max(slices.IndexFunc(p.shown, func(r pickerRow) bool { return r.Key == keep }), 0))
}

// SetColumnsAndRows replaces the column titles and the rows, which hold that
// many cells, as SetRows does.
func (p *picker) SetColumnsAndRows(cols []string, rows []pickerRow) {
	p.cols = cols
	p.SetRows(rows)
}

// SetSize fits the picker to w×h cells.
func (p *picker) SetSize(w, h int) {
	p.w, p.h = w, h
	p.layout()
	p.filter.SetWidth(max(w-4, 1))
}

// layout sizes the columns and the table. Columns take the width their cells
// need; the widest give way first when the room is short, and the last column
// takes any room left over. The table drops its rows first and takes them
// again from scroll: it draws them against each new set of columns, and a
// row with more cells than columns panics.
func (p *picker) layout() {
	p.table.SetRows(nil)
	defer p.scroll()
	if p.w == 0 {
		// Not sized yet. The table still needs its columns before it takes rows.
		cols := make([]table.Column, len(p.cols))
		for i, c := range p.cols {
			cols[i] = table.Column{Title: c, Width: max(ansi.StringWidth(c), 1)}
		}
		p.table.SetColumns(cols)
		return
	}
	widths := make([]int, len(p.cols))
	for i, c := range p.cols {
		widths[i] = ansi.StringWidth(c)
	}
	for _, r := range p.shown {
		for i := range p.cols {
			if i < len(r.Cells) {
				widths[i] = max(widths[i], ansi.StringWidth(r.Cells[i]))
			}
		}
	}
	room := p.w - cellPad*len(p.cols)
	for sum(widths) > room {
		widest := 0
		for i, w := range widths {
			if w > widths[widest] {
				widest = i
			}
		}
		if widths[widest] <= minColumn {
			break
		}
		widths[widest]--
	}
	if extra := room - sum(widths); extra > 0 && len(widths) > 0 {
		widths[len(widths)-1] += extra
	}
	cols := make([]table.Column, len(p.cols))
	for i, c := range p.cols {
		cols[i] = table.Column{Title: c, Width: max(widths[i], 1)}
	}
	p.table.SetColumns(cols)
	p.table.SetWidth(p.w)
	p.table.SetHeight(1 + p.visible())
}

func sum(xs []int) int {
	t := 0
	for _, x := range xs {
		t += x
	}
	return t
}

// Update handles a key: it moves the cursor, or edits the filter.
func (p *picker) Update(msg tea.Msg) tea.Cmd {
	if w, ok := wheelOf(msg); ok {
		p.move(w.Delta)
		return nil
	}
	k, isKey := msg.(tea.KeyPressMsg)
	if !isKey {
		return nil
	}
	if p.typing {
		return p.typeFilter(k)
	}
	switch k.String() {
	case "/":
		p.typing = true
		p.layout()
		return p.filter.Focus()
	case "esc":
		if p.filter.Value() != "" {
			p.clear()
		}
		return nil
	}
	n := p.visible()
	switch {
	case bkey.Matches(k, p.keys.LineUp):
		p.move(-1)
	case bkey.Matches(k, p.keys.LineDown):
		p.move(1)
	case bkey.Matches(k, p.keys.PageUp):
		p.move(-n)
	case bkey.Matches(k, p.keys.PageDown):
		p.move(n)
	case bkey.Matches(k, p.keys.HalfPageUp):
		p.move(-max(n/2, 1))
	case bkey.Matches(k, p.keys.HalfPageDown):
		p.move(max(n/2, 1))
	case bkey.Matches(k, p.keys.GotoTop):
		p.SetCursor(0)
	case bkey.Matches(k, p.keys.GotoBottom):
		p.SetCursor(len(p.shown) - 1)
	}
	return nil
}

func (p *picker) typeFilter(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		p.typing = false
		p.filter.Blur()
		p.clear()
		return nil
	case "enter":
		p.typing = false
		p.filter.Blur()
		p.layout()
		return nil
	}
	before := p.filter.Value()
	var cmd tea.Cmd
	p.filter, cmd = p.filter.Update(k)
	if p.filter.Value() != before {
		p.apply("") // the best match is first, so the cursor goes there
	}
	return cmd
}

func (p *picker) clear() {
	p.filter.SetValue("")
	p.apply("")
}

// Keys are the bindings the picker adds to the help line.
func (p *picker) Keys() []bkey.Binding {
	if p.typing {
		return []bkey.Binding{binding("enter", "enter", "keep"), binding("esc", "esc", "clear")}
	}
	if p.filter.Value() != "" {
		return []bkey.Binding{binding("/", "/", "search"), binding("esc", "esc", "clear filter")}
	}
	return []bkey.Binding{binding("/", "/", "search")}
}

// View draws the table, with the filter line under it while one is in use.
func (p *picker) View() string {
	v := p.table.View()
	if !p.Filtering() {
		return v
	}
	line := p.filter.View()
	if !p.typing {
		line = theme.Dim.Render("/ " + p.filter.Value())
	}
	return v + "\n" + line
}
