package tui

import (
	"cmp"
	"fmt"
	"os/exec"
	"slices"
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

// The keys that start and end insert mode, as in vi. Insert mode sends esc to
// the session, so ctrl+n leaves it.
const (
	enterInsertKey = "i"
	leaveInsertKey = "ctrl+n"
)

// echoDelay is how long to wait after typing before reading the screen back,
// so the session has drawn what was typed.
var echoDelay = 100 * time.Millisecond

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
	prof *tau.Profile
	sup  *supervisor
	*master
	infos   []session.Info
	preview map[string][]string
	// efforts names the effort each session works on, by tau.SessionKey.
	efforts map[string]string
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

func newSessions(prof *tau.Profile, sup *supervisor) *sessions {
	m := newMaster(true, "PROFILE", "NAME", "TYPE", "STATE", "EFFORT", "CREATED", "LAST ACTIVE")
	m.split = splitThirds
	m.det.follow = true
	return &sessions{
		prof: prof, sup: sup, now: time.Now, master: m,
		input: newInput("session name (empty for a random one)", 40),
	}
}

func (s *sessions) Name() string    { return "sessions" }
func (s *sessions) Capturing() bool { return s.naming || s.master.Capturing() }

func (s *sessions) Focus(pane int) {
	s.master.Focus(pane)
	if !s.master.detailFocused() {
		s.insert = false
	}
}

// Typing is true in insert mode: every key goes to the session.
func (s *sessions) Typing() bool {
	_, ok := s.selected()
	return s.insert && ok && !s.naming && s.master.detailFocused()
}

func (s *sessions) Keys() []bkey.Binding {
	if s.Typing() {
		return []bkey.Binding{binding("ctrl+n", "ctrl+n", "normal mode"), binding("any", "any key", "typed in the session")}
	}
	if s.naming {
		return []bkey.Binding{binding("enter", "enter", "create"), binding("esc", "esc", "cancel")}
	}
	keys := s.master.Keys()
	if s.master.Capturing() {
		return keys
	}
	if s.master.detailFocused() {
		return append([]bkey.Binding{binding(enterInsertKey, enterInsertKey, "insert mode")}, keys...)
	}
	return append([]bkey.Binding{binding("enter", "enter", "attach"), binding("n", "n", "new"), binding("d", "d", "kill")}, keys...)
}

// Enter loads nothing: the interface polls the sessions for every section.
func (s *sessions) Enter() tea.Cmd { return nil }

// Looking is the key of the session whose screen is on show, or "".
func (s *sessions) Looking() string {
	in, ok := s.selected()
	if !ok || s.master.Panes() < 2 {
		return ""
	}
	return tau.SessionKey(in)
}

// Animating is true while a session's screen is on show, so the interface
// sends frames to keep it live.
func (s *sessions) Animating() bool { return s.Looking() != "" }

// selectSession puts the cursor on the session with key, clearing a filter
// that hides it. It is false when there is no such session.
func (s *sessions) selectSession(key string) bool {
	find := func() int {
		return slices.IndexFunc(s.master.pick.shown, func(r pickerRow) bool { return r.Key == key })
	}
	i := find()
	if i < 0 && s.master.pick.Filtering() {
		s.master.pick.clear()
		i = find()
	}
	if i < 0 {
		return false
	}
	s.master.pick.SetCursor(i)
	return true
}

// stateText words what a session is doing for the STATE column.
func stateText(sup *supervisor, key string, now time.Time) string {
	switch sup.state(key) {
	case working:
		return "● working"
	case waiting:
		return "◆ waiting " + short(now.Sub(sup.since(key)))
	}
	return "○ idle"
}

func (s *sessions) selected() (session.Info, bool) {
	r, ok := s.master.pick.Selected()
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

func (s *sessions) setData(m snapshotMsg) {
	s.err, s.loaded = m.err, true
	s.infos, s.preview, s.efforts = m.infos, m.screens, m.efforts
	s.refill()
}

// refill rebuilds the rows from the sessions and what each is doing.
func (s *sessions) refill() {
	now := s.now()
	rows := make([]pickerRow, len(s.infos))
	for i, in := range s.infos {
		rows[i] = pickerRow{
			Key:    tau.SessionKey(in),
			Cells:  []string{in.Profile, in.Name, in.Kind, stateText(s.sup, tau.SessionKey(in), now), cmp.Or(s.efforts[tau.SessionKey(in)], render.None), short(now.Sub(in.Created)) + " ago", short(now.Sub(in.Active)) + " ago"},
			Search: in.Profile + " " + in.Name, // by name and by profile
		}
	}
	s.master.pick.SetRows(rows)
}

func (s *sessions) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case snapshotMsg:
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
	case tea.MouseMsg:
		if s.naming {
			return nil
		}
		return s.master.Update(msg)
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
		if s.master.Capturing() {
			return s.master.Update(msg)
		}
		if msg.String() == enterInsertKey && s.master.detailFocused() {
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
	p, err := s.profileOf(in.Profile)
	if err != nil {
		return screenMsg{key: tau.SessionKey(in), err: err, typed: typed}
	}
	lines, err := p.Sessions.Screen(in.Name, previewLines)
	return screenMsg{tau.SessionKey(in), lines, err, typed}
}

// profileOf returns the named profile; "" is the profile the interface was
// opened on.
func (s *sessions) profileOf(profile string) (*tau.Profile, error) {
	if profile == "" || profile == s.prof.Name {
		return s.prof, nil
	}
	return s.prof.Tau.Profile(profile)
}

// sendOutbox types everything queued into its session, then reads the screen back.
func (s *sessions) sendOutbox() tea.Cmd {
	to, batch := s.to, s.outbox
	s.outbox, s.sending = nil, true
	return func() tea.Msg {
		p, err := s.profileOf(to.Profile)
		if err == nil {
			err = p.Sessions.Send(to.Name, batch...)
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
				p, err := s.profileOf(in.Profile)
				if err != nil {
					return "", err
				}
				name, err := p.KillSession(in.Name)
				return "killed " + name, err
			})
		})
	}
	return s.master.Update(msg)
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
			created, err := s.prof.NewSession(name, "")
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
	p, err := s.profileOf(profile)
	if err != nil {
		return doneMsg{err: err}
	}
	args, err := p.Sessions.AttachArgs(name)
	if err != nil {
		return doneMsg{err: err}
	}
	return execMsg{exec.Command("docker", args...), p.Sessions.Clip}
}

func (s *sessions) View(w, h int) string {
	if msg := stateMessage(s.err, s.loaded); msg != "" {
		return messagePane("sessions", w, h, s.master.on(0), msg)
	}
	if s.naming {
		s.input.SetWidth(dialogInner(w) - 2)
		return dialog{title: "new session", body: s.input.View(), keys: s.Keys()}.over(s.panes(w, h), w, h)
	}
	return s.panes(w, h)
}

func (s *sessions) panes(w, h int) string {
	if len(s.infos) == 0 {
		return messagePane("sessions", w, h, s.master.on(0), "no sessions yet — press n to start one")
	}
	title, body := "screen", ""
	if in, ok := s.selected(); ok {
		title = in.Profile + "/" + in.Name
		body = strings.Join(s.preview[tau.SessionKey(in)], "\n")
	}
	return s.master.View(w, h, "sessions", title, body)
}
