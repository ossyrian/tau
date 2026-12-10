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
	"github.com/ossyrian/tau/internal/effort"
	"github.com/ossyrian/tau/internal/render"
	"github.com/ossyrian/tau/internal/tau"
)

// effortStep is what the efforts section is doing with the keyboard.
type effortStep int

const (
	effortBrowse effortStep = iota
	effortNaming            // typing a new effort's name
	effortNote              // typing feedback on the marked lines
	effortTarget            // choosing a session from a list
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
// effort's log as a table. In the log, the user marks the lines that concern
// them and sends a session one-time feedback on them. The feedback steers the
// agent; it is never written to the log.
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

	shown  string       // the effort the log pane shows
	marked map[int]bool // marked line numbers of the shown log

	step    effortStep
	input   textinput.Model
	note    string
	purpose targetPurpose
	target  *picker
}

func newEfforts(prof *tau.Profile) *effortsSection {
	return &effortsSection{
		prof:   prof,
		list:   newPicker("PROFILE", "NAME", "CREATED", "ENTRIES", "LAST ENTRY", "SESSIONS"),
		log:    newPicker(append([]string{" "}, effort.Columns...)...),
		target: newPicker("SESSION"),
		marked: map[int]bool{},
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

// Capturing is true while a text input, a filter or the session chooser has
// the keyboard.
func (s *effortsSection) Capturing() bool {
	return s.step != effortBrowse || s.list.Capturing() || s.log.Capturing()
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
	switch s.step {
	case effortNaming, effortNote:
		return []bkey.Binding{binding("enter", "enter", "next"), binding("esc", "esc", "cancel")}
	case effortTarget:
		return []bkey.Binding{binding("enter", "enter", "choose"), binding("j", "j/k", "move"), binding("esc", "esc", "back")}
	}
	if s.on(1) {
		if s.log.Capturing() {
			return s.log.Keys()
		}
		keys := []bkey.Binding{binding("x", "x/space", "mark"), binding("f", "f", "feedback")}
		if len(s.marked) > 0 {
			keys = append(keys, binding("esc", "esc", "clear marks"))
		}
		return append(keys, s.log.Keys()...)
	}
	if s.list.Capturing() {
		return s.list.Keys()
	}
	return append([]bkey.Binding{binding("n", "n", "new"), binding("a", "a", "activate for a session"), binding("u", "u", "deactivate")}, s.list.Keys()...)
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
		rows[i] = pickerRow{Key: e.Name, Cells: []string{s.prof.Name, e.Name, e.Created, strconv.Itoa(e.Entries), last, sessions}, Search: e.Name}
	}
	s.list.SetRows(rows)
	s.syncLog()
}

// syncLog shows the selected effort's log. Moving to another effort clears
// the marks, which belong to one log.
func (s *effortsSection) syncLog() {
	e, _ := s.selected()
	if e.Name != s.shown {
		s.shown, s.marked = e.Name, map[int]bool{}
	}
	s.fillLog()
}

func (s *effortsSection) fillLog() {
	log := s.logs[s.shown]
	rows := make([]pickerRow, 0, len(log.Entries)+len(log.Bad))
	for _, e := range log.Entries {
		mark := " "
		if s.marked[e.Line] {
			mark = "●"
		}
		cells := e.Cells(time.Local)
		rows = append(rows, pickerRow{Key: strconv.Itoa(e.Line), Cells: append([]string{mark}, cells...), Search: strings.Join(cells, " ")})
	}
	for _, n := range log.Bad {
		rows = append(rows, pickerRow{Key: "bad" + strconv.Itoa(n), Cells: []string{"×", strconv.Itoa(n), "", "", "", "not an entry"}})
	}
	s.log.SetRows(rows)
}

// markedLines are the marked lines in order, or the line under the cursor
// when none is marked.
func (s *effortsSection) markedLines() []int {
	var out []int
	for n, on := range s.marked {
		if on {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		if r, ok := s.log.Selected(); ok {
			if n, err := strconv.Atoi(r.Key); err == nil {
				out = append(out, n)
			}
		}
	}
	slices.Sort(out)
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
	switch s.step {
	case effortNaming, effortNote:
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
	}
	cmd := s.list.Update(msg)
	s.syncLog()
	return cmd
}

func (s *effortsSection) logKey(msg tea.KeyPressMsg) tea.Cmd {
	if s.log.Capturing() {
		return s.log.Update(msg)
	}
	switch msg.String() {
	case "x", "space":
		if r, ok := s.log.Selected(); ok {
			if n, err := strconv.Atoi(r.Key); err == nil {
				s.marked[n] = !s.marked[n]
				s.fillLog()
			}
		}
		return nil
	case "esc":
		if len(s.marked) > 0 && s.log.Query() == "" {
			s.marked = map[int]bool{}
			s.fillLog()
			return nil
		}
	case "f":
		if len(s.markedLines()) == 0 {
			return nil
		}
		s.step = effortNote
		s.input = newInput("what the agent should know about these lines", 60)
		return s.input.Focus()
	}
	return s.log.Update(msg)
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
		if text == "" {
			s.step = effortBrowse
			return nil
		}
		if s.step == effortNote {
			s.note = text
			return s.choose(forFeedback, s.sessions, true)
		}
		s.step = effortBrowse
		store := s.prof.Efforts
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
			_, _, err := prof.Efforts.Deactivate(session)
			return session + " works on no effort", err
		})
	}
	lines, note, to := s.markedLines(), s.note, session
	if to == newSessionKey {
		to = ""
	}
	s.marked = map[int]bool{}
	s.fillLog()
	return run("sending feedback", func() (string, error) {
		got, err := prof.SendFeedback(e.Name, lines, note, to)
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
	if s.step == effortNaming || s.step == effortNote {
		title := "new effort"
		if s.step == effortNote {
			title = fmt.Sprintf("feedback on %s, %s", s.shown, linesText(s.markedLines()))
		}
		return column(pane(title, w, 3, true, s.input.View()), s.body(w, h-3))
	}
	return s.body(w, h)
}

func linesText(lines []int) string {
	nums := make([]string, len(lines))
	for i, n := range lines {
		nums[i] = strconv.Itoa(n)
	}
	if len(lines) == 1 {
		return "line " + nums[0]
	}
	return "lines " + strings.Join(nums, ", ")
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
	info := strconv.Itoa(len(s.logs[s.shown].Entries))
	if n := len(s.marked); n > 0 {
		info = fmt.Sprintf("%d marked", n)
	}
	return column(upper, paneWithBar(s.logs[s.shown].File, info, w, bottom, s.on(1), s.log.View(), ""))
}
