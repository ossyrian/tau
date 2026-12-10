package tui

import (
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/container"
	"github.com/ossyrian/tau/internal/relay"
	"github.com/ossyrian/tau/internal/session"
	"github.com/ossyrian/tau/internal/tau"
)

// Messages that sections send to the root model, and the root sends back.
type (
	// statusMsg carries a fresh snapshot to every section.
	statusMsg tau.Status
	// tickMsg is the status timer. A timer from an older generation was
	// replaced by a read made sooner, and is dropped.
	tickMsg struct{ gen int }
	// pollMsg is the sessions timer, with generations as tickMsg has.
	pollMsg struct{ gen int }
	// snapshotMsg carries every session and its screen to every section.
	snapshotMsg struct {
		infos   []session.Info
		screens map[string][]string // by tau.SessionKey
		// efforts names the effort each session works on, by tau.SessionKey.
		efforts map[string]string
		err     error
		at      time.Time
	}
	// frameMsg fires often; the active section may refresh something live.
	frameMsg struct{}
	// clearNoticeMsg ends the notice it was set for, unless another replaced it.
	clearNoticeMsg struct{ seq int }
	// runMsg asks the root to run fn in the background and show its notice.
	runMsg struct {
		label string
		fn    func() (notice string, err error)
	}
	// doneMsg is the result of a runMsg.
	doneMsg struct {
		notice string
		err    error
	}
	// confirmMsg asks the root to ask the user first; run happens on "y".
	confirmMsg struct {
		prompt string
		run    func() tea.Cmd
		// danger says something is lost on yes: the dialog draws in red.
		danger bool
	}
	// execMsg asks the root to hand the terminal to cmd until it exits. With a
	// clip, Ctrl+V on the terminal first copies the host clipboard image.
	execMsg struct {
		cmd  *exec.Cmd
		clip relay.Clipboard
	}
	// execDoneMsg says the terminal came back.
	execDoneMsg struct{ err error }
	// reloadMsg tells the active section to re-read its data.
	reloadMsg struct{}
)

// run is the usual way for a section to start background work.
func run(label string, fn func() (string, error)) tea.Cmd {
	return func() tea.Msg { return runMsg{label, fn} }
}

// confirm asks before something is lost: sessions, files or settings.
func confirm(prompt string, then func() tea.Cmd) tea.Cmd {
	return func() tea.Msg { return confirmMsg{prompt, then, true} }
}

// ask asks before something slow that loses nothing.
func ask(prompt string, then func() tea.Cmd) tea.Cmd {
	return func() tea.Msg { return confirmMsg{prompt, then, false} }
}

// outcomeNotice words a lifecycle result for the notice line.
func outcomeNotice(o container.Outcome, err error) (string, error) {
	if err != nil {
		return "", err
	}
	text, hint := o.Text()
	if hint != "" {
		text += " (" + hint + ")"
	}
	return text, nil
}
