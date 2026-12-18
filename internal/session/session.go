// Package session manages the Pi sessions that run in tmux inside the tau
// container. Each session's tmux name is its identity.
package session

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/ossyrian/tau/internal/envfile"
	"github.com/ossyrian/tau/internal/relay"
	"github.com/ossyrian/tau/internal/shell"
	"golang.org/x/term"
)

// Docker runs the docker CLI.
type Docker interface {
	// Output runs `docker <args>` and returns its stdout.
	Output(args ...string) (string, error)
	// Exec is Output with stdin.
	Exec(stdin io.Reader, args ...string) (string, error)
	// Run runs `docker <args>` attached to the terminal.
	Run(args ...string) error
}

// Manager runs the `tau sessions` commands for one profile. Every tmux command
// runs as the profile's user, so each profile has its own tmux server and its
// sessions are invisible to the others.
type Manager struct {
	D         Docker
	Container string
	// Profile and User name the profile and its container user.
	Profile, User string
	// PiCmd is the command a new session runs.
	PiCmd string
	// Home is the profile user's home in the container. A new session gets a
	// PATH that holds the shim directory and this home's own bin directories.
	Home string
	// EnvFile holds the profile's variables for a new session. They reach
	// only sessions started afterwards. They go into the tmux server's global
	// environment, so any session started from inside one (a subagent)
	// inherits them without being told. They never go in an argument list:
	// another profile's user can read any process's arguments.
	EnvFile string
	// Workspace is the directory a new session starts in. It is also passed to
	// the session as TAU_WORKSPACE, so tools find the profile's workspace.
	Workspace string
	// Rand returns a default session name.
	Rand func() string
	// Loc is the time zone for listed times.
	Loc *time.Location
	// Clip, when set, brings the host clipboard image into an attached
	// session on Ctrl+V.
	Clip relay.Clipboard
}

var (
	namePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	// The same socket and config the container's tmux uses everywhere.
	tmuxArgs = []string{"tmux", "-L", "tau", "-f", "/etc/tau/tmux.conf"}
)

// Path is the PATH for a session of the user whose home is home: the proxy
// shims first, then the user's own tools. The image's PATH names /home/pi,
// which another profile's user cannot enter.
func Path(home string) string {
	return "/opt/tau/shims:" + home + "/.local/bin:" + home + "/scripts:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
}

// RandomName returns 8 lowercase hex characters.
func RandomName() string {
	var b [4]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (m *Manager) execArgs(flags ...string) []string {
	return append(append([]string{"exec"}, flags...), "-u", m.User, m.Container)
}

func (m *Manager) tmux(sub ...string) (string, error) {
	args := append(m.execArgs(), tmuxArgs...)
	return m.D.Output(append(args, sub...)...)
}

func (m *Manager) attach(name string) error {
	args := append(m.execArgs("-it"), tmuxArgs...)
	return m.run(append(args, "attach", "-t", "="+name)...)
}

// run attaches the terminal to `docker <args>`. On a terminal, with a
// clipboard, it goes through a relay that watches for Ctrl+V.
func (m *Manager) run(args ...string) error {
	if m.Clip == nil || !term.IsTerminal(int(os.Stdin.Fd())) {
		return m.D.Run(args...)
	}
	return relay.New(exec.Command("docker", args...), m.Clip).Run()
}

func (m *Manager) needRunning() error {
	out, err := m.D.Output("container", "inspect", "-f", "{{.State.Running}}", m.Container)
	if err != nil || strings.TrimSpace(out) != "true" {
		return errors.New("container not running — 'tau start' first")
	}
	return nil
}

// Create starts a detached session running PiCmd and returns its name. An
// empty name picks a random one. It does not attach.
func (m *Manager) Create(name string) (string, error) { return m.CreateWith(name, "") }

// CreateWith is Create with prompt as Pi's first message. An empty prompt
// starts Pi with none.
func (m *Manager) CreateWith(name, prompt string) (string, error) {
	if err := m.needRunning(); err != nil {
		return "", err
	}
	name = cmp.Or(name, m.Rand())
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("session name must be [a-zA-Z0-9_-] (no . or :): %q", name)
	}
	// "=" makes tmux match the name exactly, not as a prefix.
	if _, err := m.tmux("has-session", "-t", "="+name); err == nil {
		return "", fmt.Errorf("session %q already exists", name)
	}
	vars, err := m.env()
	if err != nil {
		return "", err
	}
	args := []string{"new-session", "-d", "-s", name}
	if m.Workspace != "" {
		args = append(args, "-c", m.Workspace, "-e", "TAU_WORKSPACE="+m.Workspace)
	}
	cmd := m.PiCmd
	if prompt != "" {
		cmd += " -- " + shell.Quote(prompt)
	}
	if m.Home != "" {
		// tmux takes PATH from the process that started its server, here
		// the image's PATH with /home/pi in it, whatever -e says. So the
		// command sets PATH itself.
		// umask 002: the git proxy runs as another user in the workspace's
		// group and must be able to write what the agent wrote.
		cmd = "umask 002 && exec env PATH=" + shell.Quote(Path(m.Home)) + " " + cmd
	}
	args = append(args, cmd)
	if vars == nil {
		if _, err := m.tmux(args...); err != nil {
			return "", err
		}
		return name, nil
	}
	if err := m.createWithEnv(name, args, vars); err != nil {
		return "", err
	}
	return name, nil
}

// createWithEnv runs one tmux call that sets the global environment from vars
// and then runs newSession, so the server exists and the session starts with
// the variables. tmux makes the session even when a line of the script fails,
// so a failure kills it.
func (m *Manager) createWithEnv(name string, newSession []string, vars []envfile.Var) error {
	call := slices.Concat(m.execArgs("-i"), tmuxArgs, []string{"source-file", "-", ";"}, newSession)
	if _, err := m.D.Exec(strings.NewReader(m.envScript(vars)), call...); err != nil {
		m.tmux("kill-session", "-t", "="+name)
		return fmt.Errorf("env: %w", err)
	}
	return nil
}

// env returns the profile's variables; nil when there is no EnvFile, and
// empty but not nil when the file holds none.
func (m *Manager) env() ([]envfile.Var, error) {
	if m.EnvFile == "" {
		return nil, nil
	}
	vars, err := envfile.List(m.EnvFile)
	if err != nil {
		return nil, fmt.Errorf("env: %w", err)
	}
	if vars == nil {
		vars = []envfile.Var{}
	}
	return vars, nil
}

// envKeysVar names the global tmux variable that records which variables
// envScript set, so a key since removed from .env can be unset.
const envKeysVar = "TAU_ENV_KEYS"

// envScript returns the tmux commands that make vars the server's global
// environment. tmux gives a new session only that environment plus its own
// -e flags, so a session started from inside another (a subagent) gets them
// too. A key that an earlier script set and vars no longer holds is unset.
// Reading the marker fails when no script set it or no server runs, and then
// there is nothing to unset.
func (m *Manager) envScript(vars []envfile.Var) string {
	keys := make([]string, len(vars))
	for i, v := range vars {
		keys[i] = v.Key
	}
	var b strings.Builder
	if out, err := m.tmux("show-environment", "-g", envKeysVar); err == nil {
		_, old, _ := strings.Cut(strings.TrimSpace(out), "=")
		for _, k := range strings.Split(old, ",") {
			if k != "" && !slices.Contains(keys, k) {
				fmt.Fprintf(&b, "set-environment -gu -- %s\n", shell.Quote(k))
			}
		}
	}
	for _, v := range vars {
		fmt.Fprintf(&b, "set-environment -g -- %s %s\n", shell.Quote(v.Key), shell.Quote(v.Value))
	}
	fmt.Fprintf(&b, "set-environment -g -- %s %s\n", shell.Quote(envKeysVar), shell.Quote(strings.Join(keys, ",")))
	return b.String()
}

type row struct {
	name              string
	created, activity time.Time
	effortFrom        string
}

const rowFormat = "#{session_name}|#{session_created}|#{session_activity}"

func (m *Manager) rows() ([]row, error) {
	out, err := m.tmux("list-sessions", "-F", rowFormat)
	if err != nil {
		return nil, nil // tmux exits non-zero when it has no server: no sessions
	}
	var rows []row
	for line := range strings.SplitSeq(out, "\n") {
		if r, ok := m.parseRow(line); ok {
			rows = append(rows, r)
		}
	}
	return rows, nil
}

// parseRow reads one line of rowFormat, and the snapshot's fourth field, the
// session's TAU_EFFORT_FROM, when it is there.
func (m *Manager) parseRow(line string) (row, bool) {
	f := strings.Split(line, "|")
	if len(f) != 3 && len(f) != 4 {
		return row{}, false
	}
	c, err1 := strconv.ParseInt(f[1], 10, 64)
	a, err2 := strconv.ParseInt(f[2], 10, 64)
	if err1 != nil || err2 != nil {
		return row{}, false
	}
	r := row{name: f[0], created: time.Unix(c, 0).In(m.Loc), activity: time.Unix(a, 0).In(m.Loc)}
	if len(f) == 4 {
		r.effortFrom = f[3]
	}
	return r, true
}

func (m *Manager) info(r row) Info {
	kind := "session"
	if strings.HasPrefix(r.name, "sa-") {
		kind = "subagent"
	}
	return Info{Name: r.name, Profile: m.Profile, Kind: kind, Created: r.created, Active: r.activity, EffortFrom: r.effortFrom}
}

// Info describes one session.
type Info struct {
	Name string
	// Profile is the profile that owns the session.
	Profile string
	// Kind is "subagent" for a name starting "sa-" (Pi's naming), else "session".
	Kind            string
	Created, Active time.Time
	// EffortFrom is the session's TAU_EFFORT_FROM: the sessions it takes an
	// effort from, nearest first, as name@created. Only Snapshot reads it.
	EffortFrom string
}

// Sessions returns the sessions in tmux's order. No sessions is not an error.
func (m *Manager) Sessions() ([]Info, error) {
	if err := m.needRunning(); err != nil {
		return nil, err
	}
	rows, _ := m.rows()
	infos := make([]Info, 0, len(rows))
	for _, r := range rows {
		infos = append(infos, m.info(r))
	}
	return infos, nil
}

// snapshotScript prints, for each session, "@@@", its rowFormat line and its
// TAU_EFFORT_FROM, then the text of its pane with its colours as escape
// sequences (-e). No session name is ever part of the script.
const snapshotScript = `tmux -L tau -f /etc/tau/tmux.conf list-sessions -F '` + rowFormat + `' 2>/dev/null |
while IFS= read -r row; do
  from=$(tmux -L tau -f /etc/tau/tmux.conf show-environment -t "=${row%%|*}" TAU_EFFORT_FROM 2>/dev/null | sed -n 's/^TAU_EFFORT_FROM=//p')
  printf '@@@%s|%s\n' "$row" "$from"
  tmux -L tau -f /etc/tau/tmux.conf capture-pane -p -e -t "=${row%%|*}:" 2>/dev/null
done`

// Snapshot lists the sessions with the last n non-blank lines of each screen,
// keyed by name, in one docker call. It does not check that the container
// runs: a caller that polls knows that already.
func (m *Manager) Snapshot(n int) ([]Info, map[string][]string, error) {
	text, err := m.D.Output(append(m.execArgs(), "sh", "-c", snapshotScript)...)
	if err != nil {
		return nil, nil, err
	}
	var infos []Info
	screens := map[string][]string{}
	var lines []string
	flush := func() {
		if len(infos) > 0 {
			screens[infos[len(infos)-1].Name] = tail(lines, n)
		}
	}
	for l := range strings.SplitSeq(text, "\n") {
		if rest, ok := strings.CutPrefix(l, "@@@"); ok {
			if r, ok := m.parseRow(rest); ok {
				flush()
				infos, lines = append(infos, m.info(r)), nil
				continue
			}
		}
		lines = append(lines, l)
	}
	flush()
	return infos, screens, nil
}

// blank is true for a line with nothing visible: only spaces and escapes.
func blank(l string) bool { return strings.TrimSpace(ansi.Strip(l)) == "" }

// tail is the last n lines of a screen, without trailing spaces and without
// blank lines at either end.
func tail(lines []string, n int) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(l, " \t\r")
	}
	for len(out) > 0 && blank(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	for len(out) > 0 && blank(out[0]) {
		out = out[1:]
	}
	return out
}

// Screen returns the last n non-blank lines on one session's screen, with its
// colours as escape sequences.
func (m *Manager) Screen(name string, n int) ([]string, error) {
	text, err := m.tmux("capture-pane", "-p", "-e", "-t", "="+name+":")
	if err != nil {
		return nil, err
	}
	return tail(strings.Split(text, "\n"), n), nil
}

// Input is one thing typed into a session: literal Text, or a Key named as
// tmux names it (Enter, BSpace, Up, C-c, M-x).
type Input struct{ Text, Key string }

// tmuxArg protects an argument's trailing ";" from tmux, which reads an
// argument that ends in ";" as the end of a command, and "\;" as a literal ";".
func tmuxArg(a string) string {
	if rest, ok := strings.CutSuffix(a, ";"); ok {
		return rest + `\;`
	}
	return a
}

// Send types the inputs into the named session, in order, with one tmux call.
func (m *Manager) Send(name string, in ...Input) error {
	var sub []string
	for i, x := range in {
		if i > 0 {
			sub = append(sub, ";") // tmux's command separator
		}
		sub = append(sub, "send-keys", "-t", "="+name+":")
		if x.Key != "" {
			sub = append(sub, tmuxArg(x.Key))
			continue
		}
		sub = append(sub, "-l", "--", tmuxArg(x.Text))
	}
	if len(sub) == 0 {
		return nil
	}
	_, err := m.tmux(sub...)
	return err
}

// resolve returns the session named q: an exact match, else a unique prefix.
func (m *Manager) resolve(q string) (string, error) {
	rows, _ := m.rows()
	if len(rows) == 0 {
		return "", errors.New("no active sessions")
	}
	var matches []string
	for _, r := range rows {
		if r.name == q {
			return q, nil
		}
		if strings.HasPrefix(r.name, q) {
			matches = append(matches, r.name)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no session matching '%s'", q)
	case 1:
		return matches[0], nil
	}
	return "", fmt.Errorf("ambiguous '%s' — matches multiple sessions", q)
}

// Kill ends the session matching name.
func (m *Manager) Kill(name string) (string, error) {
	if err := m.needRunning(); err != nil {
		return "", err
	}
	if name == "" {
		return "", errors.New("usage: tau sessions kill <name>")
	}
	full, err := m.resolve(name)
	if err != nil {
		return "", err
	}
	if _, err := m.tmux("kill-session", "-t", "="+full); err != nil {
		return "", err
	}
	return full, nil
}

// AttachArgs resolves name and returns the docker arguments that attach a terminal to that session. A caller that owns the
// terminal, like the TUI, runs them itself.
func (m *Manager) AttachArgs(name string) ([]string, error) {
	if err := m.needRunning(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, errors.New("usage: tau sessions attach <name>")
	}
	full, err := m.resolve(name)
	if err != nil {
		return nil, err
	}
	return append(append(m.execArgs("-it"), tmuxArgs...), "attach", "-t", "="+full), nil
}

// Attach connects the terminal to the session matching name.
func (m *Manager) Attach(name string) error {
	args, err := m.AttachArgs(name)
	if err != nil {
		return err
	}
	return m.run(args...)
}

// Shell opens an interactive zsh as the profile's user, in the directory and
// with the PATH and variables a new session gets. The variables reach docker
// in a file only this user can read, removed when the shell ends.
func (m *Manager) Shell() error {
	if err := m.needRunning(); err != nil {
		return err
	}
	vars, err := m.env()
	if err != nil {
		return err
	}
	flags := []string{"-it"}
	if vars != nil {
		dir, err := os.MkdirTemp("", "tau-env-")
		if err != nil {
			return fmt.Errorf("env: %w", err)
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "env")
		if err := os.WriteFile(path, []byte(dockerEnvFile(vars)), 0o600); err != nil {
			return fmt.Errorf("env: %w", err)
		}
		flags = append(flags, "--env-file", path)
	}
	if m.Home != "" {
		flags = append(flags, "-e", "PATH="+Path(m.Home))
	}
	if m.Workspace != "" {
		flags = append(flags, "-w", m.Workspace, "-e", "TAU_WORKSPACE="+m.Workspace)
	}
	// umask 002, as in Create: the git proxy must be able to write what the
	// shell writes.
	return m.D.Run(append(m.execArgs(flags...), "sh", "-c", "umask 002 && exec zsh")...)
}

// dockerEnvFile writes vars as KEY=value lines. Every line has "=": docker
// copies a bare KEY from the host's environment.
func dockerEnvFile(vars []envfile.Var) string {
	var b strings.Builder
	for _, v := range vars {
		b.WriteString(v.Key + "=" + v.Value + "\n")
	}
	return b.String()
}

// AttachNew connects the terminal to the session just made by Create.
func (m *Manager) AttachNew(name string) error {
	return m.attach(name)
}
