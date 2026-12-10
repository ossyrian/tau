package tui

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	bkey "charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/ossyrian/tau/internal/build"
	"github.com/ossyrian/tau/internal/relay"
	"github.com/ossyrian/tau/internal/tau"
	"github.com/ossyrian/tau/internal/theme"
)

// How often the interface asks docker for news. Each poll is rescheduled only
// when the last one has answered, so a slow docker never has two of a kind
// in flight. A blurred window polls rarely: nobody is watching.
var (
	// pollInterval is how often the sessions and their screens are read: one
	// docker call per profile. It sets how soon a stopped agent is noticed.
	pollInterval        = 2 * time.Second
	blurredPollInterval = 10 * time.Second
	// tickInterval is how often the container, image and skill status are
	// read. They change when tau acts, and tau refreshes them then.
	tickInterval        = 10 * time.Second
	blurredTickInterval = 60 * time.Second
	// frameInterval is how often the screen of the session on show is read,
	// while one is on show and the window has the focus.
	frameInterval = 250 * time.Millisecond
)

// How long a notice stays on the bottom line.
var (
	noticeTTL = 5 * time.Second
	errorTTL  = 10 * time.Second
)

// noticeKind is how a notice on the bottom line reads: done, a warning about
// something skipped, or a failure.
type noticeKind int

const (
	noticeOK noticeKind = iota
	noticeWarn
	noticeErr
)

// repeatClick is how soon a click on the same cell counts as the tail of a
// double click and is ignored, so it does not act on what the first one opened.
const repeatClick = 400 * time.Millisecond

// statusHeight is the sidebar's top: the brand, three status rows and a gap.
// The menu's heading comes next, then its items.
const statusHeight = 5

// bell rings the terminal: with the window in the background, the user may be
// in another one and would not see the title change.
var bell = tea.Raw("\a")

var errNotRunning = errors.New("container not running — 'tau start' first")

// Root is the interactive interface, laid out as lazygit is: a column of panes
// on the left (status, then the list of sections), the active section's panes
// on the right, and a help line under both. All sizes come from the terminal.
//
// Root is the only bubbletea model. It polls docker, owns the supervisor that
// tells which sessions wait for the user, and hands sections their data.
type Root struct {
	prof     *tau.Profile
	sections []section
	nav      list.Model
	active   int
	focus    int // -1 the menu; 0 and up, a pane of the active section
	// resume is the pane the focus left for the menu, so l, → or tab return to
	// it. Opening another section resets it to the first pane.
	resume int
	w, h   int
	status tau.Status
	sup    *supervisor

	blurred             bool
	polling, refreshing bool
	pollGen, tickGen    int
	framing             bool
	lastClick           image.Point
	lastClickAt         time.Time
	spin                spinner.Model
	busy                string // label of the running background job; "" when idle
	help                help.Model
	showAll             bool
	notice              string
	noticeKind          noticeKind
	noticeSeq           int
	prompt              *confirmMsg
	// warnings is tau's stderr while the interface owns the terminal.
	warnings *warnings
}

// NewRoot builds the interface on top of prof. From then on the interface owns
// the terminal, so tau's warnings go to its bottom line.
func NewRoot(prof *tau.Profile) Root {
	sup := newSupervisor()
	warn := &warnings{}
	prof.Tau.SetStderr(warn)
	m := Root{
		prof:     prof,
		sup:      sup,
		warnings: warn,
		focus:    -1, // start on the menu, so j and k pick a section at once
		nav:      newNav(),
		spin:     newSpinner(),
		help:     newHelp(80),
		sections: []section{
			newHome(prof, sup), newSessions(prof, sup), newEfforts(prof), newSkills(prof), newPackages(prof),
			newEnv(prof), newProxies(prof), newWorkspaces(prof),
		},
	}
	m.syncNav()
	return m
}

// Init reads the status and the sessions at once and opens the first section.
func (m Root) Init() tea.Cmd {
	return tea.Batch(m.refresh(), m.poll(), m.sections[m.active].Enter())
}

// refresh reads the status now, unless a read is on its way.
func (m *Root) refresh() tea.Cmd {
	if m.refreshing {
		return nil
	}
	m.refreshing, m.tickGen = true, m.tickGen+1
	prof := m.prof
	return func() tea.Msg { return statusMsg(prof.Status()) }
}

// poll reads every session and its screen now, unless a read is on its way.
func (m *Root) poll() tea.Cmd {
	if m.polling {
		return nil
	}
	m.polling, m.pollGen = true, m.pollGen+1
	prof := m.prof
	return func() tea.Msg {
		infos, screens, err := prof.Tau.Snapshot(previewLines)
		if err != nil {
			if st, e := prof.Tau.Container.State(); e == nil && !st.Running {
				err = errNotRunning
			}
		}
		if err != nil {
			return snapshotMsg{err: err, at: time.Now()}
		}
		efforts, err := prof.Tau.SessionEfforts(infos)
		return snapshotMsg{infos, screens, efforts, err, time.Now()}
	}
}

func (m Root) interval(focused, blurred time.Duration) time.Duration {
	if m.blurred {
		return blurred
	}
	return focused
}

// show puts a notice on the bottom line until its time is up or another
// replaces it. It joins a multi-line text, such as a docker error, into one
// line.
func (m *Root) show(text string, kind noticeKind) tea.Cmd {
	m.noticeSeq++
	m.notice, m.noticeKind = strings.Join(strings.Fields(cleanLog(text)), " "), kind
	ttl, seq := noticeTTL, m.noticeSeq
	if kind != noticeOK {
		ttl = errorTTL
	}
	return tea.Tick(ttl, func(time.Time) tea.Msg { return clearNoticeMsg{seq} })
}

// forwardAll sends msg to every section and gathers their commands.
func (m *Root) forwardAll(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	for _, s := range m.sections {
		cmds = append(cmds, s.Update(msg))
	}
	return tea.Batch(cmds...)
}

func (m *Root) goTo(i int) tea.Cmd {
	n := len(m.sections)
	m.active = ((i % n) + n) % n
	m.resume = 0
	m.syncNav()
	cmd := m.sections[m.active].Enter()
	if _, ok := m.sections[m.active].(*sessions); ok {
		return tea.Batch(cmd, m.poll())
	}
	return cmd
}

// badge is the count beside a section name, or "".
func (m Root) badge(name string) string {
	n := 0
	switch name {
	case "sessions":
		n = len(m.sup.waiting())
	case "skills":
		n = m.status.SkillsPending
	case "packages":
		n = len(m.status.Drift.RuntimeOnly) + len(m.status.Drift.Changed)
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

// syncNav makes the nav list match the sections, the badges and the selection.
func (m *Root) syncNav() {
	items := make([]list.Item, len(m.sections))
	for i, s := range m.sections {
		items[i] = navItem{s.Name(), m.badge(s.Name())}
	}
	m.nav.SetItems(items)
	m.nav.Select(m.active)
}

// Update handles a message, then brings the rest of the state in line with
// it: the focus, what the user is looking at, the frames and the prefetch.
func (m Root) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	next.syncFocus()
	return next, tea.Batch(cmd, next.warn(), next.look(), next.frames(), next.prefetch())
}

// warn shows the warnings written outside a job. A job's own warnings wait
// for its outcome and share its notice.
func (m *Root) warn() tea.Cmd {
	if m.busy != "" {
		return nil
	}
	return m.notify("", noticeOK)
}

// notify shows text, then the warnings written since the last notice. With a
// warning, a notice that reports success reads as a warning.
func (m *Root) notify(text string, kind noticeKind) tea.Cmd {
	parts := m.warnings.take()
	if len(parts) > 0 && kind == noticeOK {
		kind = noticeWarn
	}
	if text != "" {
		parts = append([]string{text}, parts...)
	}
	if len(parts) == 0 {
		return nil
	}
	return m.show(strings.Join(parts, " · "), kind)
}

// syncFocus keeps the focus on a pane that exists (a section can lose its
// detail pane) and tells each section whether it has the keyboard.
func (m *Root) syncFocus() {
	if m.focus >= m.sections[m.active].Panes() {
		m.focus = 0
	}
	for i, s := range m.sections {
		if i == m.active {
			s.Focus(m.focus)
		} else {
			s.Focus(-1)
		}
	}
}

// look acknowledges the waiting session whose screen the user has on show.
func (m *Root) look() tea.Cmd {
	s, ok := m.sections[m.active].(*sessions)
	if !ok || m.blurred {
		return nil
	}
	if key := s.Looking(); key != "" && m.sup.state(key) == waiting {
		m.sup.acknowledge(key)
		s.refill()
		m.syncNav()
	}
	return nil
}

// frames starts the frame timer while the active section shows something
// live and the window has the focus; it stops by itself otherwise.
func (m *Root) frames() tea.Cmd {
	a, ok := m.sections[m.active].(interface{ Animating() bool })
	if m.framing || m.blurred || !ok || !a.Animating() {
		return nil
	}
	m.framing = true
	return tea.Tick(frameInterval, func(time.Time) tea.Msg { return frameMsg{} })
}

// prefetch lets the active section load the detail text around its cursor.
func (m *Root) prefetch() tea.Cmd {
	if p, ok := m.sections[m.active].(interface{ Prefetch() tea.Cmd }); ok {
		return p.Prefetch()
	}
	return nil
}

func (m *Root) resize() {
	left, _, rows := m.layout()
	m.nav.SetSize(max(left-1, 1), max(rows-statusHeight-1, 1))
	m.help.SetWidth(m.w - 1)
}

func (m Root) update(msg tea.Msg) (Root, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.resize()
		return m, nil

	case tea.FocusMsg:
		m.blurred = false
		return m, tea.Batch(m.refresh(), m.poll())

	case tea.BlurMsg:
		m.blurred = true
		return m, nil

	case statusMsg:
		m.status, m.refreshing = tau.Status(msg), false
		m.syncNav()
		gen := m.tickGen
		next := tea.Tick(m.interval(tickInterval, blurredTickInterval), func(time.Time) tea.Msg { return tickMsg{gen} })
		return m, tea.Batch(next, m.forwardAll(msg))

	case tickMsg:
		if msg.gen != m.tickGen {
			return m, nil
		}
		return m, m.refresh()

	case snapshotMsg:
		m.polling = false
		var cmds []tea.Cmd
		if msg.err == nil {
			started := m.sup.observe(msg.at, msg.screens)
			if len(started) > 0 && m.blurred {
				cmds = append(cmds, bell)
			}
		}
		m.syncNav()
		gen := m.pollGen
		cmds = append(cmds, m.forwardAll(msg),
			tea.Tick(m.interval(pollInterval, blurredPollInterval), func(time.Time) tea.Msg { return pollMsg{gen} }))
		return m, tea.Batch(cmds...)

	case pollMsg:
		if msg.gen != m.pollGen {
			return m, nil
		}
		return m, m.poll()

	case frameMsg:
		m.framing = false
		return m, m.sections[m.active].Update(msg)

	case detailMsg:
		msg.owner.take(msg)
		return m, nil

	case clearNoticeMsg:
		if msg.seq == m.noticeSeq {
			m.notice, m.noticeKind = "", noticeOK
		}
		return m, nil

	case runMsg:
		if m.busy != "" {
			return m, m.show("busy: "+m.busy+" is still running", noticeErr)
		}
		m.busy, m.notice = msg.label, ""
		fn := msg.fn
		return m, tea.Batch(m.spin.Tick, func() tea.Msg {
			notice, err := fn()
			return doneMsg{notice, err}
		})

	case doneMsg:
		m.busy = ""
		text, kind := msg.notice, noticeOK
		if msg.err != nil {
			text, kind = msg.err.Error(), noticeErr
		}
		return m, tea.Batch(m.notify(text, kind), m.refresh(), m.poll(), m.forwardAll(reloadMsg{}))

	case spinner.TickMsg:
		if m.busy == "" {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case confirmMsg:
		m.prompt = &msg
		return m, nil

	case execMsg:
		done := func(err error) tea.Msg { return execDoneMsg{err} }
		if msg.clip != nil {
			return m, tea.Exec(relay.New(msg.cmd, msg.clip), done)
		}
		return m, tea.ExecProcess(msg.cmd, done)

	case execDoneMsg:
		var shown tea.Cmd
		if msg.err != nil {
			shown = m.show(msg.err.Error(), noticeErr)
		}
		return m, tea.Batch(shown, m.refresh(), m.poll(), m.forwardAll(reloadMsg{}))

	case tea.KeyPressMsg:
		return m.key(msg)

	case tea.MouseMsg:
		return m.mouse(msg)
	}
	return m, m.forwardAll(msg)
}

func (m Root) key(msg tea.KeyPressMsg) (Root, tea.Cmd) {
	k := msg.String()
	if cur := m.sections[m.active]; isTyping(cur) {
		return m, cur.Update(msg) // insert mode owns every key, ctrl+c included
	}
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	if m.prompt != nil {
		p := m.prompt
		m.prompt = nil
		if k == "y" {
			return m, p.run()
		}
		return m, nil
	}
	cur := m.sections[m.active]
	if cur.Capturing() {
		return m, cur.Update(msg)
	}
	switch k {
	case "q":
		return m, tea.Quit
	case "?":
		m.showAll = !m.showAll
		m.resize()
		return m, nil
	case "w":
		return m.nextWaiting()
	case "tab":
		m.cycle(1)
		return m, nil
	case "shift+tab":
		m.cycle(-1)
		return m, nil
	}
	if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
		if i := int(k[0] - '1'); i < len(m.sections) {
			m.focus = 0
			return m, m.goTo(i)
		}
		return m, nil
	}
	if m.focus < 0 {
		return m.menuKey(msg)
	}
	if k == "h" || k == "left" {
		m.resume, m.focus = m.focus, -1
		return m, nil
	}
	return m, cur.Update(msg)
}

// nextWaiting opens the first session waiting for the user, with its screen
// focused so i answers it at once.
func (m Root) nextWaiting() (Root, tea.Cmd) {
	keys := m.sup.waiting()
	if len(keys) == 0 {
		return m, m.show("no session is waiting for you", noticeOK)
	}
	for i, s := range m.sections {
		if ss, ok := s.(*sessions); ok && ss.selectSession(keys[0]) {
			m.active, m.focus = i, 1
			m.syncNav()
			return m, nil
		}
	}
	return m, nil
}

// cycle moves the focus d panes through the active section's panes and
// wraps. It never lands on the menu. From the menu it enters the section.
func (m *Root) cycle(d int) {
	if m.focus < 0 {
		m.focus = m.resume
		return
	}
	n := m.sections[m.active].Panes()
	m.focus = ((m.focus+d)%n + n) % n
}

// menuKey handles a key while the menu has the focus: the list's cursor keys
// pick the section, and l, → or enter move into it.
func (m Root) menuKey(msg tea.KeyPressMsg) (Root, tea.Cmd) {
	switch msg.String() {
	case "l", "right", "enter":
		m.focus = m.resume
		return m, nil
	}
	var cmd tea.Cmd
	m.nav, cmd = m.nav.Update(msg)
	if i := m.nav.Index(); i != m.active {
		return m, m.goTo(i)
	}
	return m, cmd
}

// mouse routes a click or wheel turn by where it lands: the menu, or the main
// area. A click in the main area focuses the pane under it, then goes to the
// section with coordinates relative to the section's top-left corner. A text
// input or a confirmation owns the screen, so they ignore the mouse. A click
// on the cell that just acted, within repeatClick, is the tail of a double
// click and is ignored.
func (m Root) mouse(msg tea.MouseMsg) (Root, tea.Cmd) {
	if m.prompt != nil || m.sections[m.active].Capturing() || tooSmall(m.w, m.h) {
		return m, nil
	}
	left, _, rows := m.layout()
	at := msg.Mouse()
	click, isClick := msg.(tea.MouseClickMsg)
	if isClick && at.Button != tea.MouseLeft {
		return m, nil
	}
	if isClick {
		cell := image.Pt(click.X, click.Y)
		if cell == m.lastClick && time.Since(m.lastClickAt) < repeatClick {
			return m, nil
		}
	}
	switch {
	case at.Y >= rows: // the help line
		return m, nil
	case at.X >= left:
		cur := m.sections[m.active]
		if isClick {
			if p := cur.PaneAt(at.Y); p < cur.Panes() {
				m.focus = p
			}
		}
		cmd := cur.Update(shifted(msg, -left, 0))
		if isClick && cmd != nil {
			m.lastClick, m.lastClickAt = image.Pt(click.X, click.Y), time.Now()
		}
		return m, cmd
	case at.Y < statusHeight: // the status pane has nothing to click
		return m, nil
	}
	return m.menuMouse(msg, at.Y-statusHeight-1) // -1: the pane's border
}

// menuMouse handles a click or wheel turn on line y of the menu list.
func (m Root) menuMouse(msg tea.MouseMsg, y int) (Root, tea.Cmd) {
	if w, ok := wheelOf(msg); ok {
		return m, m.goTo(min(max(m.active+w.Delta, 0), len(m.sections)-1))
	}
	if _, ok := msg.(tea.MouseClickMsg); ok {
		// The list may be paged: line 0 is item Index-Cursor.
		if i := m.nav.Index() - m.nav.Cursor() + y; y >= 0 && i < len(m.sections) {
			m.focus = 0
			return m, m.goTo(i)
		}
	}
	return m, nil
}

// shifted moves a mouse message's position by (dx, dy).
func shifted(msg tea.MouseMsg, dx, dy int) tea.MouseMsg {
	mm := msg.Mouse()
	mm.X, mm.Y = mm.X+dx, mm.Y+dy
	switch msg := msg.(type) {
	case wheelMsg:
		return wheelMsg{mm, msg.Delta}
	case tea.MouseClickMsg:
		return tea.MouseClickMsg(mm)
	case tea.MouseReleaseMsg:
		return tea.MouseReleaseMsg(mm)
	case tea.MouseWheelMsg:
		return tea.MouseWheelMsg(mm)
	}
	return tea.MouseMotionMsg(mm)
}

// statusRow is a row in crush's resource style: a dot coloured by state, then
// the text.
func statusRow(dot lipgloss.Style, glyph, text string) string {
	return " " + dot.Render(glyph) + " " + text
}

// sidebar is the left column: the brand, how the container stands, and the
// menu under its heading. It is exactly w×h cells.
func (m Root) sidebar(w, h int) string {
	brand := " " + theme.Brand.Render("τ tau") + " "
	brand += theme.Accent.Render(strings.Repeat("╱", max(w-ansi.StringWidth(brand)-1, 0)))
	container := statusRow(theme.Dim, "○", theme.Dim.Render("not running"))
	switch {
	case m.status.Container.Running:
		container = statusRow(theme.OK, "●", "running")
	case m.status.Container.Exists:
		container = statusRow(theme.Warn, "○", "stopped")
	}
	image := statusRow(theme.Dim, "○", theme.Dim.Render("image unknown"))
	switch m.status.Image {
	case build.ImageCurrent:
		image = statusRow(theme.OK, "●", "image current")
	case build.ImageStale:
		image = statusRow(theme.Warn, "●", "image stale")
	case build.ImageMissing:
		image = statusRow(theme.Warn, "●", "image missing")
	}
	profile := statusRow(theme.Dim, "◇", m.prof.Name)
	top := lipgloss.JoinVertical(lipgloss.Left, brand, container, image, profile, "")
	menu := rule(w, m.focus < 0) + "\n" + m.nav.View()
	return lipgloss.NewStyle().Width(w).Height(h).MaxWidth(w).MaxHeight(h).Render(top + "\n" + menu)
}

// navKeys are the keys that move around, whatever the section.
var navKeys = []bkey.Binding{
	binding("h", "h/l ←/→", "menu/section"),
	binding("tab", "tab/shift+tab", "next/previous pane of the section"),
	binding("j", "j/k ↓/↑", "move in the focused pane"),
	binding("1", "1-9", "open a section"),
	binding("/", "/", "filter a list"),
}

// globalKeys work everywhere a text input does not have the keyboard. The
// short help line words them in as few characters as it can.
func (m Root) globalKeys() []bkey.Binding {
	if m.showAll {
		return []bkey.Binding{binding("w", "w", "next waiting session"), binding("?", "?", "fewer keys"), binding("q", "q", "quit")}
	}
	return []bkey.Binding{binding("w", "w", "waiting"), binding("?", "?", "more"), binding("q", "q", "quit")}
}

func (m Root) helpLine() string {
	switch {
	case m.busy != "":
		return m.spin.View() + " " + m.busy
	case m.notice != "" && m.noticeKind == noticeErr:
		return theme.Err.Bold(true).Render("×") + " " + theme.Err.Render(m.notice)
	case m.notice != "" && m.noticeKind == noticeWarn:
		return theme.Warn.Bold(true).Render("!") + " " + theme.Warn.Render(m.notice)
	case m.notice != "":
		return theme.OK.Bold(true).Render("✓") + " " + m.notice
	}
	cur := m.sections[m.active]
	if isTyping(cur) || cur.Capturing() {
		return m.help.ShortHelpView(cur.Keys())
	}
	if m.showAll {
		own := cur.Keys()
		if m.focus < 0 {
			own = []bkey.Binding{binding("j", "↑↓/jk", "section"), binding("l", "→/l/enter", "open")}
		}
		return m.help.FullHelpView([][]bkey.Binding{own, navKeys, m.globalKeys()})
	}
	var keys []bkey.Binding
	if m.focus < 0 {
		keys = []bkey.Binding{binding("j", "↑↓/jk", "section"), binding("l", "→/l", "open")}
	} else {
		keys = append(keys, cur.Keys()...)
		if cur.Panes() > 1 {
			keys = append(keys, binding("tab", "tab", "pane"))
		}
		keys = append(keys, binding("h", "←/h", "menu"))
	}
	return m.help.ShortHelpView(append(keys, m.globalKeys()...))
}

// layout divides the terminal: the left column's width, and the rows above the
// help.
func (m Root) layout() (left, right, rows int) { return m.layoutAt(m.w, m.h) }

func (m Root) layoutAt(w, h int) (left, right, rows int) {
	left = sidebarWidth(w)
	return left, w - left, h - m.helpHeight()
}

// helpHeight is one line, or the full help's rows while ? shows it.
func (m Root) helpHeight() int {
	if !m.showAll {
		return 1
	}
	return min(lipgloss.Height(m.helpLine()), max(m.h-minHeight, 1))
}

// helpView is the help cut to the terminal: JoinVertical would otherwise
// widen every line to match a longer one.
func (m Root) helpView() string {
	return lipgloss.NewStyle().PaddingLeft(1).MaxWidth(m.w).MaxHeight(m.helpHeight()).Render(m.helpLine())
}

// title is the window title: it says how many sessions wait for the user, so
// a glance at a tab or the dock shows it.
func (m Root) title() string {
	if n := len(m.sup.waiting()); n > 0 {
		return fmt.Sprintf("tau · %d waiting", n)
	}
	return "tau"
}

// dialog draws a confirmation in a box over the middle of the screen: a
// title with a ╱ rule, the question, then its keys. A question about losing
// something draws in red.
func (m Root) dialog(screen string) string {
	width := min(60, m.w-4)
	edge := theme.Accent
	if m.prompt.danger {
		edge = theme.Err
	}
	inner := width - 6
	title := edge.Bold(true).Render("Confirm") + " " + edge.Faint(true).Render(strings.Repeat("╱", max(inner-8, 0)))
	body := title + "\n\n" + lipgloss.NewStyle().Width(inner).Render(m.prompt.prompt) + "\n\n" +
		"y" + theme.Dim.Render(" yes") + theme.Border.Render(" · ") + theme.Dim.Render("any other key cancels")
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(edge.GetForeground()).
		Padding(1, 2).Width(width).Render(body)
	x, y := (m.w-lipgloss.Width(box))/2, (m.h-lipgloss.Height(box))/2
	return lipgloss.NewCompositor(lipgloss.NewLayer(screen),
		lipgloss.NewLayer(box).X(max(x, 0)).Y(max(y, 0)).Z(1)).Render()
}

func (m Root) View() tea.View {
	var v tea.View
	if tooSmall(m.w, m.h) {
		v = tea.NewView(tooSmallView(m.w, m.h))
	} else {
		left, right, rows := m.layout()
		sidebar := m.sidebar(left, rows)
		main := m.sections[m.active].View(right, rows)
		screen := column(row(sidebar, main), m.helpView())
		if m.prompt != nil {
			screen = m.dialog(screen)
		}
		v = tea.NewView(screen)
	}
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.ReportFocus = true
	v.WindowTitle = m.title()
	return v
}
