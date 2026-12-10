package tui

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	bkey "charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/ossyrian/tau/internal/effort"
	"github.com/ossyrian/tau/internal/render"
	"github.com/ossyrian/tau/internal/tau"
	"github.com/ossyrian/tau/internal/theme"
)

// effortStep is what the efforts section is doing with the keyboard.
type effortStep int

const (
	effortBrowse   effortStep = iota
	effortNaming              // typing a new effort's name
	effortNote                // typing feedback on the marked events
	effortAnnotate            // typing the comment of an annotation
	effortComment             // typing a comment on the effort
	effortTarget              // choosing a session from a list
)

// targetPurpose is what the chosen session is for.
type targetPurpose int

const (
	forFeedback targetPurpose = iota
	forActivate
	forDeactivate
)

// newSessionKey is the chooser row that starts a new session.
const newSessionKey = "+new"

var errNoSession = errors.New("no session to choose; start one in sessions")

type effortsLoadedMsg struct {
	list []effort.Effort
	logs map[string]effort.Log
	err  error
}

// effortsSection is two panes: the profile's efforts, and the selected
// effort's log as a table. In the log, the user annotates an event with a
// verdict, comments on the effort, and marks the events that concern them to
// send a session one-time feedback on them. Annotations and comments go into
// the log; the feedback steers the agent and is never written to it.
type effortsSection struct {
	focus
	prof *tau.Profile
	list *picker
	log  *picker
	h    int // the height View last drew, to tell which pane a row belongs to

	efforts  []effort.Effort
	logs     map[string]effort.Log
	sessions []string // this profile's sessions, from the last snapshot
	err      error
	loaded   bool

	shown  string          // the effort the log pane shows
	marked map[string]bool // the ids of the marked events of the shown log

	step    effortStep
	input   textinput.Model
	note    string
	purpose targetPurpose
	target  *picker
	// annotating is the event and verdict of the annotation being typed.
	annotating effort.Event
	verdict    string

	// expanded is the row shown in full, as YAML, in a pane that floats over
	// the section; nil when the pane is closed.
	expanded *expansion
	yaml     *detail
}

// expansion is one row in full: an effort, or an event of its log.
type expansion struct {
	title string
	text  string // YAML
}

func newEfforts(prof *tau.Profile) *effortsSection {
	return &effortsSection{
		prof:   prof,
		list:   newPicker("PROFILE", "NAME", "CREATED", "EVENTS", "LAST EVENT", "SESSIONS"),
		log:    newPicker(append([]string{" "}, effort.Columns...)...),
		target: newPicker("SESSION"),
		marked: map[string]bool{},
		yaml:   newDetail(),
	}
}

// Name is the menu label.
func (s *effortsSection) Name() string { return "efforts" }

// Panes is the list and, while there is an effort, its log.
func (s *effortsSection) Panes() int {
	if len(s.efforts) == 0 {
		return 1
	}
	return 2
}

// PaneAt is the list above the split, the log below it.
func (s *effortsSection) PaneAt(y int) int {
	if top, _ := splitHeight(s.h); s.Panes() == 2 && y >= top {
		return 1
	}
	return 0
}

// Capturing is true while a text input, a filter, the session chooser or the
// floating log has the keyboard.
func (s *effortsSection) Capturing() bool {
	return s.expanded != nil || s.step != effortBrowse || s.list.Capturing() || s.log.Capturing()
}

// Enter loads the efforts and their logs.
func (s *effortsSection) Enter() tea.Cmd { return s.load() }

func (s *effortsSection) load() tea.Cmd {
	store := s.prof.Efforts
	return func() tea.Msg {
		list, err := store.List()
		if err != nil {
			return effortsLoadedMsg{err: err}
		}
		logs := make(map[string]effort.Log, len(list))
		for _, e := range list {
			log, err := store.Read(e.Name)
			if err != nil {
				return effortsLoadedMsg{err: err}
			}
			logs[e.Name] = log
		}
		return effortsLoadedMsg{list, logs, nil}
	}
}

// Keys lists the bindings for the help line.
func (s *effortsSection) Keys() []bkey.Binding {
	if s.expanded != nil {
		return []bkey.Binding{binding("e", "e/esc", "close"), binding("j", "j/k", "scroll"), binding("ctrl+d", "ctrl+d/u", "half page")}
	}
	switch s.step {
	case effortNaming, effortNote, effortAnnotate, effortComment:
		return []bkey.Binding{binding("enter", "enter", "next"), binding("esc", "esc", "cancel")}
	case effortTarget:
		return []bkey.Binding{binding("enter", "enter", "choose"), binding("j", "j/k", "move"), binding("esc", "esc", "back")}
	}
	if s.on(1) {
		if s.log.Capturing() {
			return s.log.Keys()
		}
		keys := []bkey.Binding{
			binding("g", "g/b/n", "good/bad/neutral"), binding("c", "c", "comment on the effort"),
			binding("x", "x/space", "mark"), binding("f", "f", "feedback"), binding("e", "e", "expand"),
		}
		if len(s.marked) > 0 {
			keys = append(keys, binding("esc", "esc", "clear marks"))
		}
		return append(keys, s.log.Keys()...)
	}
	if s.list.Capturing() {
		return s.list.Keys()
	}
	return append([]bkey.Binding{binding("n", "n", "new"), binding("a", "a", "activate for a session"), binding("u", "u", "deactivate"), binding("e", "e", "expand")}, s.list.Keys()...)
}

func (s *effortsSection) selected() (effort.Effort, bool) {
	r, ok := s.list.Selected()
	if !ok {
		return effort.Effort{}, false
	}
	i := slices.IndexFunc(s.efforts, func(e effort.Effort) bool { return e.Name == r.Key })
	if i < 0 {
		return effort.Effort{}, false
	}
	return s.efforts[i], true
}

func (s *effortsSection) setData(m effortsLoadedMsg) {
	s.err, s.loaded = m.err, true
	if m.err != nil {
		return
	}
	s.efforts, s.logs = m.list, m.logs
	rows := make([]pickerRow, len(s.efforts))
	for i, e := range s.efforts {
		last := render.None
		if !e.Last.IsZero() {
			last = short(time.Since(e.Last)) + " ago"
		}
		sessions := cmp.Or(strings.Join(e.Sessions, ", "), render.None)
		rows[i] = pickerRow{Key: e.Name, Cells: []string{s.prof.Name, e.Name, e.Created, strconv.Itoa(e.Events), last, sessions}, Search: e.Name}
	}
	s.list.SetRows(rows)
	s.syncLog()
}

// syncLog shows the selected effort's log. Moving to another effort clears
// the marks, which belong to one log.
func (s *effortsSection) syncLog() {
	e, _ := s.selected()
	if e.Name != s.shown {
		s.shown, s.marked = e.Name, map[string]bool{}
	}
	s.fillLog()
}

func (s *effortsSection) fillLog() {
	log := s.logs[s.shown]
	rows := make([]pickerRow, 0, len(log.Events)+len(log.Bad))
	for _, e := range log.Events {
		mark := " "
		if s.marked[e.ID] {
			mark = "●"
		}
		cells := e.Cells(time.Local)
		rows = append(rows, pickerRow{Key: e.ID, Cells: append([]string{mark}, cells...), Search: strings.Join(cells, " ")})
	}
	for _, n := range log.Bad {
		rows = append(rows, pickerRow{Key: badKey + strconv.Itoa(n), Cells: []string{"×", "line " + strconv.Itoa(n), "", "", "", "", "not an event"}})
	}
	s.log.SetRows(rows)
}

// badKey starts the key of a row for a line that is not an event.
const badKey = "bad:"

// markedEvents are the ids of the marked events in the log's order, or the
// event under the cursor when none is marked.
func (s *effortsSection) markedEvents() []string {
	var out []string
	for _, e := range s.logs[s.shown].Events {
		if s.marked[e.ID] {
			out = append(out, e.ID)
		}
	}
	if len(out) == 0 {
		if e, ok := s.eventUnderCursor(); ok {
			out = append(out, e.ID)
		}
	}
	return out
}

// Update handles a message. Each snapshot reloads the logs while the section
// has the focus, since agents append to them as they work.
func (s *effortsSection) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case effortsLoadedMsg:
		s.setData(msg)
	case snapshotMsg:
		s.sessions = s.sessions[:0]
		for _, in := range msg.infos {
			if in.Profile == s.prof.Name {
				s.sessions = append(s.sessions, in.Name)
			}
		}
		if s.loaded && (s.on(0) || s.on(1)) {
			return s.load()
		}
	case reloadMsg:
		return s.load()
	case tea.MouseMsg:
		return s.mouse(msg)
	case tea.KeyPressMsg:
		return s.key(msg)
	}
	return nil
}

// mouse scrolls or selects in the pane under the pointer. A row's line in the
// picker is one less than its line in the pane, below the heading.
func (s *effortsSection) mouse(msg tea.MouseMsg) tea.Cmd {
	if s.expanded != nil {
		return s.yaml.Update(msg)
	}
	if s.step != effortBrowse {
		return nil
	}
	at := msg.Mouse()
	top, _ := splitHeight(s.h)
	p, y := s.list, at.Y-1
	if s.PaneAt(at.Y) == 1 {
		p, y = s.log, at.Y-top-1
	}
	if _, ok := wheelOf(msg); ok {
		cmd := p.Update(msg)
		s.syncLog()
		return cmd
	}
	if c, ok := msg.(tea.MouseClickMsg); ok && c.Button == tea.MouseLeft {
		p.Click(y)
		s.syncLog()
	}
	return nil
}

func (s *effortsSection) key(msg tea.KeyPressMsg) tea.Cmd {
	if s.expanded != nil {
		if k := msg.String(); k == "e" || k == "esc" {
			s.expanded = nil
			return nil
		}
		return s.yaml.Update(msg)
	}
	switch s.step {
	case effortNaming, effortNote, effortAnnotate, effortComment:
		return s.typing(msg)
	case effortTarget:
		return s.choosing(msg)
	}
	if s.on(1) {
		return s.logKey(msg)
	}
	if s.list.Capturing() {
		cmd := s.list.Update(msg)
		s.syncLog()
		return cmd
	}
	e, ok := s.selected()
	switch msg.String() {
	case "n":
		s.step = effortNaming
		s.input = newInput("effort name: lowercase words joined by hyphens", 50)
		return s.input.Focus()
	case "a":
		if !ok {
			return nil
		}
		var free []string
		for _, n := range s.sessions {
			if !slices.Contains(e.Sessions, n) {
				free = append(free, n)
			}
		}
		return s.choose(forActivate, free, false)
	case "u":
		if !ok {
			return nil
		}
		return s.choose(forDeactivate, e.Sessions, false)
	case "e":
		if ok {
			text, err := e.YAML(time.Local)
			s.expand(e.Name, text, err)
		}
		return nil
	}
	cmd := s.list.Update(msg)
	s.syncLog()
	return cmd
}

func (s *effortsSection) logKey(msg tea.KeyPressMsg) tea.Cmd {
	if s.log.Capturing() {
		return s.log.Update(msg)
	}
	switch k := msg.String(); k {
	case "x", "space":
		if e, ok := s.eventUnderCursor(); ok {
			s.marked[e.ID] = !s.marked[e.ID]
			s.fillLog()
		}
		return nil
	case "esc":
		if len(s.marked) > 0 && s.log.Query() == "" {
			s.marked = map[string]bool{}
			s.fillLog()
			return nil
		}
	case "f":
		if len(s.markedEvents()) == 0 {
			return nil
		}
		s.step = effortNote
		s.input = newInput("what the agent should know about these events", 60)
		return s.input.Focus()
	case "g", "b", "n":
		e, ok := s.eventUnderCursor()
		if !ok {
			return nil
		}
		s.step, s.annotating = effortAnnotate, e
		s.verdict = map[string]string{"g": effort.Good, "b": effort.Bad, "n": effort.Neutral}[k]
		placeholder := "comment (optional); enter writes the annotation"
		if s.verdict == effort.Neutral {
			placeholder = "comment: what about this event"
		}
		s.input = newInput(placeholder, 60)
		return s.input.Focus()
	case "c":
		s.step = effortComment
		s.input = newInput("comment on the effort as a whole", 60)
		return s.input.Focus()
	case "e":
		if e, ok := s.eventUnderCursor(); ok {
			text, err := e.YAML(time.Local)
			s.expand(fmt.Sprintf("%s, event %s", s.logs[s.shown].File, effort.Short(e.ID)), text, err)
		}
		return nil
	}
	return s.log.Update(msg)
}

// eventUnderCursor is the event the cursor is on. A line that is not an
// event has none.
func (s *effortsSection) eventUnderCursor() (effort.Event, bool) {
	r, ok := s.log.Selected()
	if !ok {
		return effort.Event{}, false
	}
	events := s.logs[s.shown].Events
	i := slices.IndexFunc(events, func(e effort.Event) bool { return e.ID == r.Key })
	if i < 0 {
		return effort.Event{}, false
	}
	return events[i], true
}

// expand opens the floating pane on one row's YAML.
func (s *effortsSection) expand(title, text string, err error) {
	if err != nil {
		text = "# " + err.Error()
	}
	s.expanded = &expansion{title, text}
	s.yaml.vp.GotoTop()
}

// yamlLines are the expanded row as coloured YAML, wrapped to w cells.
func (s *effortsSection) yamlLines(w int) []string {
	var wrapped []string
	for l := range strings.Lines(s.expanded.text) {
		wrapped = append(wrapped, hang(strings.TrimSuffix(l, "\n"), w)...)
	}
	return strings.Split(highlight("yaml", strings.Join(wrapped, "\n")), "\n")
}

// hang wraps a YAML line to w cells. The lines it wraps onto start under the
// value, so the keys stay in a clear column.
func hang(line string, w int) []string {
	if ansi.StringWidth(line) <= w {
		return []string{line}
	}
	indent := len(line) - len(strings.TrimLeft(line, " -"))
	if i := strings.Index(line, ": "); i >= 0 && i+2 <= w/2 {
		indent = i + 2
	}
	parts := strings.Split(ansi.Wrap(line[indent:], max(w-indent, 1), ""), "\n")
	parts[0] = line[:indent] + parts[0]
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.Repeat(" ", indent) + parts[i]
	}
	return parts
}

// float draws the expanded row over screen, the section's w×h cells, in a
// box as tall as the row needs and the section allows.
func (s *effortsSection) float(screen string, w, h int) string {
	bw := max(w-4, 20)
	pw := bw - 2
	iw, _ := inner(pw, 1)
	lines := s.yamlLines(iw)
	ph := min(len(lines)+1, max(h-4, 3))
	bh := ph + 2
	_, ih := inner(pw, ph)
	s.yaml.SetSize(iw, ih)
	s.yaml.vp.SetContentLines(lines)
	body := paneWithBar(s.expanded.title, "yaml", pw, ph, true, s.yaml.View(), s.yaml.Bar())
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(theme.Accent.GetForeground()).Render(body)
	return lipgloss.NewCompositor(lipgloss.NewLayer(screen),
		lipgloss.NewLayer(box).X(max((w-bw)/2, 0)).Y(max((h-bh)/2, 0)).Z(1)).Render()
}

// choose opens the session chooser with sessions, and with a row for a new
// session when withNew is set.
func (s *effortsSection) choose(purpose targetPurpose, sessions []string, withNew bool) tea.Cmd {
	var rows []pickerRow
	if withNew {
		rows = append(rows, pickerRow{Key: newSessionKey, Cells: []string{"+ new session"}})
	}
	for _, n := range sessions {
		rows = append(rows, pickerRow{Key: n, Cells: []string{"○ " + n}})
	}
	if len(rows) == 0 {
		return func() tea.Msg { return doneMsg{err: errNoSession} }
	}
	s.step, s.purpose = effortTarget, purpose
	s.target.SetRows(rows)
	s.target.SetCursor(0)
	return nil
}

func (s *effortsSection) typing(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		s.step = effortBrowse
		s.input.Blur()
		return nil
	case "enter":
		text := strings.TrimSpace(s.input.Value())
		s.input.Blur()
		step := s.step
		s.step = effortBrowse
		store, shown := s.prof.Efforts, s.shown
		if step == effortAnnotate && (text != "" || s.verdict != effort.Neutral) {
			target, verdict := s.annotating, s.verdict
			return run("annotating", func() (string, error) {
				_, err := store.Annotate(shown, target.ID, verdict, text)
				return effort.VerdictText(verdict) + " on event " + effort.Short(target.ID), err
			})
		}
		if text == "" {
			return nil
		}
		switch step {
		case effortNote:
			s.note = text
			return s.choose(forFeedback, s.sessions, true)
		case effortComment:
			return run("commenting", func() (string, error) {
				e, err := store.Comment(shown, text)
				return "commented on " + shown + " as event " + effort.Short(e.ID), err
			})
		}
		return run("starting "+text, func() (string, error) {
			e, err := store.New(text)
			return "started the effort " + e.Name, err
		})
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	return cmd
}

func (s *effortsSection) choosing(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		s.step = effortBrowse
		return nil
	case "enter":
		r, ok := s.target.Selected()
		e, sel := s.selected()
		s.step = effortBrowse
		if !ok || !sel {
			return nil
		}
		return s.act(e, r.Key)
	}
	return s.target.Update(msg)
}

// act does what the chosen session was for.
func (s *effortsSection) act(e effort.Effort, session string) tea.Cmd {
	prof := s.prof
	switch s.purpose {
	case forActivate:
		return run("activating "+e.Name, func() (string, error) {
			_, err := prof.ActivateEffort(e.Name, session)
			return session + " works on " + e.Name, err
		})
	case forDeactivate:
		return run("deactivating "+e.Name, func() (string, error) {
			_, _, err := prof.DeactivateEffort(session)
			return session + " works on no effort", err
		})
	}
	ids, note, to := s.markedEvents(), s.note, session
	if to == newSessionKey {
		to = ""
	}
	s.marked = map[string]bool{}
	s.fillLog()
	return run("sending feedback", func() (string, error) {
		got, err := prof.SendFeedback(e.Name, ids, note, to)
		if to == "" {
			return "started " + got + " with the feedback", err
		}
		return "sent the feedback to " + got, err
	})
}

// View draws the section in w×h cells.
func (s *effortsSection) View(w, h int) string {
	s.h = h
	if msg := stateMessage(s.err, s.loaded); msg != "" {
		return messagePane("efforts", w, h, s.on(0), msg)
	}
	if title, ok := s.inputTitle(); ok {
		return column(pane(title, w, 3, true, s.input.View()), s.body(w, h-3))
	}
	if s.expanded != nil {
		return s.float(s.body(w, h), w, h)
	}
	return s.body(w, h)
}

// inputTitle is the title of the text input while one is open.
func (s *effortsSection) inputTitle() (string, bool) {
	switch s.step {
	case effortNaming:
		return "new effort", true
	case effortNote:
		return fmt.Sprintf("feedback on %s, %s", s.shown, eventsText(s.markedEvents())), true
	case effortAnnotate:
		return fmt.Sprintf("%s on %s, event %s", effort.VerdictText(s.verdict), s.shown, effort.Short(s.annotating.ID)), true
	case effortComment:
		return "comment on " + s.shown, true
	}
	return "", false
}

func eventsText(ids []string) string {
	short := make([]string, len(ids))
	for i, id := range ids {
		short[i] = effort.Short(id)
	}
	if len(ids) == 1 {
		return "event " + short[0]
	}
	return "events " + strings.Join(short, ", ")
}

func (s *effortsSection) body(w, h int) string {
	if len(s.efforts) == 0 {
		return messagePane("efforts", w, h, s.on(0), "no efforts. Press n to start one.")
	}
	top, bottom := splitHeight(h)
	iw, ih := inner(w, top)
	s.list.SetSize(iw, ih)
	count := strconv.Itoa(s.list.Total())
	upper := paneWithBar("efforts", count, w, top, s.on(0), s.list.View(), "")
	bw, bh := inner(w, bottom)
	if s.step == effortTarget {
		s.target.SetSize(bw, bh)
		title := map[targetPurpose]string{forFeedback: "send the feedback to", forActivate: "activate " + s.shown + " for", forDeactivate: "deactivate " + s.shown + " for"}[s.purpose]
		return column(upper, pane(title, w, bottom, true, s.target.View()))
	}
	s.log.SetSize(bw, bh)
	info := strconv.Itoa(len(s.logs[s.shown].Events))
	if n := len(s.marked); n > 0 {
		info = fmt.Sprintf("%d marked", n)
	}
	return column(upper, paneWithBar(s.logs[s.shown].File, info, w, bottom, s.on(1), s.log.View(), ""))
}
