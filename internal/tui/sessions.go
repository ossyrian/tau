package tui

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	bkey "charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/render"
	"github.com/ossyrian/tau/internal/session"
	"github.com/ossyrian/tau/internal/tau"
)

// previewLines is how many lines of each session's screen to fetch.
const previewLines = 40

// The keys that start and end insert mode. Ctrl+I is Tab to a terminal
// that does not report modifiers apart (see tea.KeyboardEnhancements).
const (
	enterInsertKey = "ctrl+i"
	leaveInsertKey = "ctrl+n"
)

// echoDelay is how long to wait after typing before reading the screen back,
// so the session has drawn what was typed.
var echoDelay = 100 * time.Millisecond

type sessionsLoadedMsg struct {
	infos   []session.Info
	preview map[string][]string
	err     error
}

// screenMsg is a fresh screen for one session. typed is true when it follows
// a batch of input rather than a timed refresh.
type screenMsg struct {
	key   string
	lines []string
	err   error
	typed bool
}

// sessions lists every profile's sessions. The pane beside the list shows the
// screen of the selected one, in colour, and takes typing while it has the focus.
type sessions struct {
	prof    *tau.Profile
	m       *master
	infos   []session.Info
	preview map[string][]string
	err     error
	loaded  bool
	naming  bool
	input   textinput.Model
	now     func() time.Time

	// insert is true while keys go to the selected session. It is off whenever
	// the screen pane loses the focus.
	insert bool

	// Keys typed into a session wait here while a batch is being sent, so
	// they reach the session in order.
	outbox  []session.Input
	to      session.Info // the session the outbox is for
	sending bool
	// refreshing is true while a timed refresh of the screen is on its way,
	// so slow docker calls do not pile up.
	refreshing bool
}

func newSessions(prof *tau.Profile) section {
	m := newMaster(true, "PROFILE", "NAME", "TYPE", "CREATED", "LAST ACTIVE")
	m.split = splitThirds
	m.det.follow = true
	return &sessions{
		prof: prof, now: time.Now, m: m,
		input: newInput("session name (empty for a random one)", 40),
	}
}

func (s *sessions) Name() string     { return "sessions" }
func (s *sessions) Capturing() bool  { return s.naming || s.m.Capturing() }
func (s *sessions) Panes() int       { return s.m.Panes() }
func (s *sessions) PaneAt(y int) int { return s.m.PaneAt(y) }

func (s *sessions) Focus(pane int) {
	s.m.Focus(pane)
	if !s.m.detailFocused() {
		s.insert = false
	}
}

// Typing is true in insert mode: every key goes to the session.
func (s *sessions) Typing() bool {
	_, ok := s.selected()
	return s.insert && ok && !s.naming && s.m.detailFocused()
}

func (s *sessions) Keys() []bkey.Binding {
	if s.Typing() {
		return []bkey.Binding{binding("ctrl+n", "ctrl+n", "normal mode"), binding("any", "any key", "typed in the session")}
	}
	if s.naming {
		return []bkey.Binding{binding("enter", "enter", "create"), binding("esc", "esc", "cancel")}
	}
	keys := s.m.Keys()
	if s.m.Capturing() {
		return keys
	}
	if s.m.detailFocused() {
		return append([]bkey.Binding{binding("ctrl+i", "ctrl+i", "insert mode")}, keys...)
	}
	return append([]bkey.Binding{binding("enter", "enter", "attach"), binding("n", "n", "new"), binding("d", "d", "kill")}, keys...)
}

func (s *sessions) load() tea.Cmd {
	prof := s.prof
	return func() tea.Msg {
		infos, err := prof.Tau.Sessions()
		if err != nil {
			return sessionsLoadedMsg{err: err}
		}
		pv, _ := prof.Tau.Preview(previewLines) // a failed preview is not worth hiding the list for
		return sessionsLoadedMsg{infos: infos, preview: pv}
	}
}

func (s *sessions) Enter() tea.Cmd { return s.load() }

func (s *sessions) selected() (session.Info, bool) {
	r, ok := s.m.pick.Selected()
	if !ok {
		return session.Info{}, false
	}
	for _, in := range s.infos {
		if tau.SessionKey(in) == r.Key {
			return in, true
		}
	}
	return session.Info{}, false
}

func (s *sessions) setData(m sessionsLoadedMsg) {
	s.err, s.loaded = m.err, true
	s.infos, s.preview = m.infos, m.preview
	now := s.now()
	rows := make([]pickerRow, len(s.infos))
	for i, in := range s.infos {
		rows[i] = pickerRow{
			Key:    tau.SessionKey(in),
			Cells:  []string{in.Profile, in.Name, in.Kind, render.Ago(now, in.Created), render.Ago(now, in.Active)},
			Search: in.Profile + " " + in.Name, // by name and by profile
		}
	}
	s.m.pick.SetRows(rows)
}

func (s *sessions) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case sessionsLoadedMsg:
		s.setData(msg)
		return nil
	case screenMsg:
		return s.showScreen(msg)
	case frameMsg:
		return s.refreshScreen()
	case tea.PasteMsg:
		if s.Typing() {
			return s.queue(session.Input{Text: msg.Content})
		}
		return nil
	case reloadMsg, tickMsg:
		return s.load()
	case tea.MouseMsg:
		return s.m.Update(msg)
	case tea.KeyPressMsg:
		if s.naming {
			return s.nameInput(msg)
		}
		if s.Typing() && msg.String() == leaveInsertKey {
			s.insert = false
			return nil
		}
		if s.Typing() {
			input, ok := sessionInput(tea.Key(msg))
			if !ok {
				return nil
			}
			return s.queue(input)
		}
		if s.m.Capturing() {
			return s.m.Update(msg)
		}
		if msg.String() == enterInsertKey && s.m.detailFocused() {
			_, s.insert = s.selected()
			return nil
		}
		return s.browse(msg)
	}
	return nil
}

// queue adds input for the selected session and starts sending if no batch is
// on its way. Input queued after the selection moved still goes to the session
// it was typed into.
func (s *sessions) queue(in session.Input) tea.Cmd {
	if len(s.outbox) == 0 {
		s.to, _ = s.selected()
	}
	s.outbox = append(s.outbox, in)
	if s.sending {
		return nil
	}
	return s.sendOutbox()
}

// readScreen reads a session's screen.
func (s *sessions) readScreen(in session.Info, typed bool) screenMsg {
	m, err := s.managerOf(in.Profile)
	if err != nil {
		return screenMsg{key: tau.SessionKey(in), err: err, typed: typed}
	}
	lines, err := m.Screen(in.Name, previewLines)
	return screenMsg{tau.SessionKey(in), lines, err, typed}
}

// managerOf returns the session manager of the named profile; "" is the
// profile the interface was opened on.
func (s *sessions) managerOf(profile string) (*session.Manager, error) {
	if profile == "" || profile == s.prof.Name {
		return s.prof.Sessions, nil
	}
	p, err := s.prof.Tau.Profile(profile)
	if err != nil {
		return nil, err
	}
	return p.Sessions, nil
}

// sendOutbox types everything queued into its session, then reads the screen back.
func (s *sessions) sendOutbox() tea.Cmd {
	to, batch := s.to, s.outbox
	s.outbox, s.sending = nil, true
	return func() tea.Msg {
		m, err := s.managerOf(to.Profile)
		if err == nil {
			err = m.Send(to.Name, batch...)
		}
		if err != nil {
			return screenMsg{key: tau.SessionKey(to), err: err, typed: true}
		}
		time.Sleep(echoDelay)
		return s.readScreen(to, true)
	}
}

// refreshScreen re-reads the selected session's screen, unless a read or a
// batch of typing is already on its way.
func (s *sessions) refreshScreen() tea.Cmd {
	in, ok := s.selected()
	if !ok || s.refreshing || s.sending {
		return nil
	}
	s.refreshing = true
	return func() tea.Msg { return s.readScreen(in, false) }
}

// showScreen shows a screen and, after typing, sends whatever was typed meanwhile.
func (s *sessions) showScreen(msg screenMsg) tea.Cmd {
	if msg.typed {
		s.sending = false
	} else {
		s.refreshing = false
	}
	if msg.err != nil {
		if !msg.typed {
			return nil // the next list load reports a lost container
		}
		s.outbox = nil
		return func() tea.Msg { return doneMsg{err: msg.err} }
	}
	if s.preview == nil {
		s.preview = map[string][]string{}
	}
	s.preview[msg.key] = msg.lines
	if len(s.outbox) > 0 && !s.sending {
		return s.sendOutbox()
	}
	return nil
}

func (s *sessions) browse(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		if in, ok := s.selected(); ok {
			return s.attach(in.Profile, in.Name)
		}
		return nil
	case "n":
		s.naming = true
		s.input.SetValue("")
		return s.input.Focus()
	case "d":
		in, ok := s.selected()
		if !ok {
			return nil
		}
		return confirm(fmt.Sprintf("Kill session %q?", in.Name), func() tea.Cmd {
			return run("killing "+in.Name, func() (string, error) {
				m, err := s.managerOf(in.Profile)
				if err != nil {
					return "", err
				}
				name, err := m.Kill(in.Name)
				return "killed " + name, err
			})
		})
	}
	return s.m.Update(msg)
}

func (s *sessions) nameInput(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		s.naming = false
		s.input.Blur()
		return nil
	case "enter":
		name := strings.TrimSpace(s.input.Value())
		s.naming = false
		s.input.Blur()
		return func() tea.Msg {
			created, err := s.prof.Sessions.Create(name)
			if err != nil {
				return doneMsg{err: err}
			}
			return s.attachMsg("", created)
		}
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	return cmd
}

func (s *sessions) attach(profile, name string) tea.Cmd {
	return func() tea.Msg { return s.attachMsg(profile, name) }
}

// attachMsg hands the terminal to the named session.
func (s *sessions) attachMsg(profile, name string) tea.Msg {
	m, err := s.managerOf(profile)
	if err != nil {
		return doneMsg{err: err}
	}
	args, err := m.AttachArgs(name)
	if err != nil {
		return doneMsg{err: err}
	}
	return execMsg{exec.Command("docker", args...), m.Clip}
}

func (s *sessions) View(w, h int) string {
	if msg := stateMessage(s.err, s.loaded); msg != "" {
		return messagePane("sessions", w, h, s.m.on(0), msg)
	}
	if s.naming {
		top := 3
		return column(pane("new session", w, top, s.m.on(0), s.input.View()), s.panes(w, h-top))
	}
	return s.panes(w, h)
}

func (s *sessions) panes(w, h int) string {
	if len(s.infos) == 0 {
		return messagePane("sessions", w, h, s.m.on(0), "no sessions yet — press n to start one")
	}
	title, body := "screen", ""
	if in, ok := s.selected(); ok {
		title = in.Profile + "/" + in.Name
		body = strings.Join(s.preview[tau.SessionKey(in)], "\n")
	}
	return s.m.View(w, h, "sessions", title, body)
}
