package tui

import (
	"charm.land/bubbles/v2/help"
	bkey "charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/ossyrian/tau/internal/name"
	"github.com/ossyrian/tau/internal/theme"
)

// EffortChoice is what the user picked: an effort that exists, a new one to
// create, or nothing when Name is "".
type EffortChoice struct {
	Name string
	New  bool
}

// newKeyPrefix marks the row that creates an effort, so its key cannot clash
// with an effort's name.
const newKeyPrefix = "+"

// EffortPicker asks which effort a new session works on when the name given
// matches none: one of the efforts like it, or a new effort by that name.
type EffortPicker struct {
	query  string
	pick   *picker
	help   help.Model
	choice EffortChoice
}

// NewEffortPicker offers matches, the best first, then a new effort named
// query when that is a valid name.
func NewEffortPicker(query string, matches []string) EffortPicker {
	rows := make([]pickerRow, 0, len(matches)+1)
	for _, m := range matches {
		rows = append(rows, pickerRow{Key: m, Cells: []string{"○ " + m}})
	}
	if name.Effort.MatchString(query) {
		rows = append(rows, pickerRow{Key: newKeyPrefix + query, Cells: []string{"+ create effort " + query}})
	}
	p := newPicker("EFFORT")
	p.SetRows(rows)
	p.SetSize(60, len(rows)+1)
	return EffortPicker{query: query, pick: p, help: newHelp(60)}
}

// Choice is what the user picked once the picker has quit.
func (m EffortPicker) Choice() EffortChoice { return m.choice }

// Init starts nothing.
func (m EffortPicker) Init() tea.Cmd { return nil }

// Update moves the cursor, picks on enter and gives up on esc or q.
func (m EffortPicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		w := max(min(msg.Width-2, 80), 20)
		m.pick.SetSize(w, m.pick.Total()+1)
		m.help.SetWidth(w)
		return m, nil
	case tea.KeyPressMsg:
		if m.pick.Capturing() {
			return m, m.pick.Update(msg)
		}
		switch msg.String() {
		case "esc", "q", "ctrl+c":
			return m, tea.Quit
		case "enter":
			if r, ok := m.pick.Selected(); ok {
				if r.Key == newKeyPrefix+m.query {
					m.choice = EffortChoice{Name: m.query, New: true}
				} else {
					m.choice = EffortChoice{Name: r.Key}
				}
			}
			return m, tea.Quit
		}
	}
	return m, m.pick.Update(msg)
}

// View is drawn inline, under the command that asked.
func (m EffortPicker) View() tea.View {
	w := m.pick.w
	title := heading("no effort "+m.query, "", w+2, true)
	keys := []bkey.Binding{binding("enter", "enter", "choose"), binding("j", "j/k", "move"), binding("/", "/", "filter"), binding("esc", "esc", "cancel")}
	body := lipgloss.JoinVertical(lipgloss.Left, title, " "+m.pick.View(), " "+m.help.ShortHelpView(keys))
	if m.pick.Total() == 0 {
		body = lipgloss.JoinVertical(lipgloss.Left, title, theme.Dim.Render(" nothing like it, and it is not a valid effort name"))
	}
	return tea.NewView(body + "\n")
}
