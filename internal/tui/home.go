package tui

import (
	"fmt"
	"strings"
	"time"

	bkey "charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/build"
	"github.com/ossyrian/tau/internal/session"
	"github.com/ossyrian/tau/internal/tau"
	"github.com/ossyrian/tau/internal/theme"
)

// home is a single pane: what needs attention, one row per fact. Sessions
// waiting for the user come first, then the ones working, then the rest.
type home struct {
	focus
	prof   *tau.Profile
	sup    *supervisor
	status tau.Status
	infos  []session.Info
	now    func() time.Time
}

func newHome(prof *tau.Profile, sup *supervisor) *home {
	return &home{prof: prof, sup: sup, now: time.Now}
}

func (h *home) Name() string    { return "home" }
func (h *home) Enter() tea.Cmd  { return nil }
func (h *home) Capturing() bool { return false }
func (h *home) Panes() int      { return 1 }
func (h *home) PaneAt(int) int  { return 0 }
func (h *home) Keys() []bkey.Binding {
	return []bkey.Binding{binding("s", "s", "start"), binding("x", "x", "stop"), binding("r", "r", "restart")}
}

func (h *home) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case statusMsg:
		h.status = tau.Status(msg)
	case snapshotMsg:
		h.infos = msg.infos
	case tea.KeyPressMsg:
		switch msg.String() {
		case "s":
			return run("starting", func() (string, error) { return outcomeNotice(h.prof.Tau.Start()) })
		case "x":
			return confirm("Stop the container? Running sessions are lost.", func() tea.Cmd {
				return run("stopping", func() (string, error) { return outcomeNotice(h.prof.Tau.Stop()) })
			})
		case "r":
			return confirm("Restart the container? Running sessions are lost.", func() tea.Cmd {
				return run("restarting", func() (string, error) { return outcomeNotice(h.prof.Tau.Restart()) })
			})
		}
	}
	return nil
}

// uptime reads "5m", "1h 30m" or "2d 1h".
func uptime(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

// short reads "12s", "5m", "1h 30m": how long, in the fewest characters.
func short(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return uptime(d)
}

// sessionFacts are a row per session, by what it does: waiting, working, idle.
func (h *home) sessionFacts() [][3]string {
	now := h.now()
	var rows [][3]string
	for _, want := range []activity{waiting, working, idle} {
		for _, in := range h.infos {
			key := tau.SessionKey(in)
			if h.sup.state(key) != want {
				continue
			}
			state := "idle"
			switch want {
			case waiting:
				state = "waiting for you, " + short(now.Sub(h.sup.since(key))) + " (w answers)"
			case working:
				state = "working"
			}
			rows = append(rows, [3]string{in.Profile, "session " + in.Name, state})
		}
	}
	return rows
}

// facts are the rows of the pane: what, then how it stands.
func (h *home) facts() [][2]string {
	s := h.status
	container := "not running"
	switch {
	case s.Container.Running:
		container = "running"
		if !s.Container.Started.IsZero() {
			container += ", up " + uptime(time.Since(s.Container.Started))
		}
	case s.Container.Exists:
		container = "stopped"
	}
	drift := len(s.Drift.RuntimeOnly) + len(s.Drift.Changed)
	rows := [][2]string{
		{"container", container},
		{"image", s.Image.String()},
		{"packages", pendingText(drift, "need a decision")},
		{"skills", pendingText(s.SkillsPending, "pending restart")},
	}
	if s.Image == build.ImageStale || s.Image == build.ImageMissing {
		rows[1][1] += ", build it in packages"
	}
	for _, p := range s.Problems {
		rows = append(rows, [2]string{"problem", strings.TrimSpace(p)})
	}
	return rows
}

func pendingText(n int, what string) string {
	if n == 0 {
		return "in sync"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func (h *home) View(w, ht int) string {
	iw, ih := inner(w, ht)
	facts := h.facts()
	var rows []table.Row
	for _, f := range h.sessionFacts() {
		rows = append(rows, table.Row{f[0], f[1], f[2]})
	}
	for _, f := range facts {
		rows = append(rows, table.Row{h.prof.Name, f[0], f[1]})
	}
	t := table.New(
		table.WithColumns([]table.Column{
			{Title: "PROFILE", Width: 10}, {Title: "WHAT", Width: 20}, {Title: "STATE", Width: max(iw-30-2*3, 8)},
		}),
		table.WithRows(rows), table.WithWidth(iw), table.WithHeight(ih),
		table.WithStyles(table.Styles{Header: theme.Dim.Padding(0, 1), Cell: theme.Dim.Padding(0, 1).UnsetFaint(), Selected: theme.Selected}),
	)
	return pane("home", w, ht, h.on(0), t.View())
}
