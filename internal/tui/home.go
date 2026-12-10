package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	bkey "charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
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
	// efforts names the effort each session works on, by tau.SessionKey.
	efforts map[string]string
	now     func() time.Time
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
		h.infos, h.efforts = msg.infos, msg.efforts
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

// short reads "12s", "5m", "1h 30m": how long, in the fewest characters. A
// time in the future, from a clock that runs ahead, reads "0s".
func short(d time.Duration) string {
	d = max(d, 0)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return uptime(d)
}

// fact is one row of home: a glyph coloured by how it stands, a name and a
// description.
type fact struct {
	dot        lipgloss.Style
	glyph      string
	name, desc string
}

// group is a heading with its facts under it.
type group struct {
	title string
	facts []fact
}

// sessionGroups sort the sessions by what they do: those waiting for the
// user first, then those working, then the rest. An empty group is left out.
func (h *home) sessionGroups() []group {
	now := h.now()
	groups := []group{{title: "needs you"}, {title: "working"}, {title: "sessions"}}
	for _, in := range h.infos {
		key := tau.SessionKey(in)
		name := in.Name
		if in.Profile != h.prof.Name {
			name = key
		}
		var onEffort string
		if e := h.efforts[key]; e != "" {
			onEffort = " · effort " + e
		}
		switch h.sup.state(key) {
		case waiting:
			groups[0].facts = append(groups[0].facts, fact{theme.Warn, "◆", name, "waiting for you, " + short(now.Sub(h.sup.since(key))) + onEffort + " · w answers"})
		case working:
			groups[1].facts = append(groups[1].facts, fact{theme.OK, "●", name, "working · " + in.Kind + onEffort})
		default:
			groups[2].facts = append(groups[2].facts, fact{theme.Dim, "○", name, "idle · " + in.Kind + onEffort})
		}
	}
	return slices.DeleteFunc(groups, func(g group) bool { return len(g.facts) == 0 })
}

// containerGroup is how the container, its image and its config stand.
func (h *home) containerGroup() group {
	s := h.status
	container := fact{theme.Dim, "○", "container", "not running · s starts it"}
	switch {
	case s.Container.Running:
		container = fact{theme.OK, "●", "container", "running"}
		if !s.Container.Started.IsZero() {
			container.desc += " · up " + uptime(time.Since(s.Container.Started))
		}
	case s.Container.Exists:
		container = fact{theme.Warn, "○", "container", "stopped · s starts it"}
	}
	image := fact{theme.OK, "✓", "image", s.Image.String()}
	if s.Image == build.ImageStale || s.Image == build.ImageMissing {
		image = fact{theme.Warn, "●", "image", s.Image.String() + " · build it in packages"}
	}
	facts := []fact{
		container, image,
		pending("packages", len(s.Drift.RuntimeOnly)+len(s.Drift.Changed), "need a decision"),
		pending("skills", s.SkillsPending, "pending restart"),
	}
	for _, p := range s.Problems {
		facts = append(facts, fact{theme.Err, "×", "problem", strings.TrimSpace(p)})
	}
	return group{title: "container", facts: facts}
}

func pending(name string, n int, what string) fact {
	if n == 0 {
		return fact{theme.OK, "✓", name, "in sync"}
	}
	return fact{theme.Warn, "●", name, fmt.Sprintf("%d %s", n, what)}
}

// nameWidth is the column the names take, so the descriptions line up.
const nameWidth = 16

// row draws a fact in w cells: the glyph, the name, then the description, cut
// with … rather than wrapped.
func (f fact) row(w int) string {
	name := ansi.Truncate(f.name, nameWidth, "…")
	name += strings.Repeat(" ", nameWidth-ansi.StringWidth(name))
	return f.dot.Render(f.glyph) + " " + name + " " + theme.Dim.Render(ansi.Truncate(f.desc, max(w-nameWidth-3, 1), "…"))
}

func (h *home) View(w, ht int) string {
	iw, _ := inner(w, ht)
	var lines []string
	for _, g := range append(h.sessionGroups(), h.containerGroup()) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, theme.Dim.Render(g.title))
		for _, f := range g.facts {
			lines = append(lines, f.row(iw))
		}
	}
	return pane("home", w, ht, h.on(0), strings.Join(lines, "\n"))
}
