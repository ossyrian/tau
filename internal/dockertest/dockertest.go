// Package dockertest is a fake docker CLI for tests. It keeps the container,
// the image and each user's tmux sessions in memory and answers the calls
// tau makes the way docker and tmux would.
package dockertest

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// Session is one tmux session.
type Session struct {
	Name    string
	Created int64
	// EffortFrom is the session's TAU_EFFORT_FROM, as tmux copied it from
	// whatever created the session.
	EffortFrom string
}

// State is what the fake docker knows.
type State struct {
	Exists, Running bool
	Mounts          map[string]string
	ImageLabel      string
	Sessions        map[string][]Session
	Env             map[string]map[string]string
	// Screens holds what a session's pane shows, by session name. A session
	// with none shows "screen of <name>".
	Screens map[string]string
}

// Docker is the fake. Its zero value has no container and no image.
type Docker struct {
	mu    sync.Mutex
	State State
	// Calls records every call's arguments, and Stdin what each call read.
	Calls [][]string
	Stdin []string
	// Fail makes every call fail with this message.
	Fail string
	// Now stamps new sessions; nil means time.Now.
	Now func() time.Time
	// BuildLog is what docker build prints.
	BuildLog string
}

// Error is a failed call: what docker printed on stderr.
type Error string

func (e Error) Error() string { return string(e) }

// Output runs a call with no stdin.
func (d *Docker) Output(args ...string) (string, error) { return d.Exec(nil, args...) }

// Run runs a call attached to the terminal.
func (d *Docker) Run(args ...string) error {
	_, err := d.Exec(nil, args...)
	return err
}

// WithStdin runs a call with text on stdin and writes its output to out.
func (d *Docker) WithStdin(args []string, text string, out io.Writer) error {
	o, err := d.Exec(strings.NewReader(text), args...)
	io.WriteString(out, o)
	return err
}

// Exec runs a call with stdin and returns what it printed.
func (d *Docker) Exec(stdin io.Reader, args ...string) (string, error) {
	in := ""
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		in = string(b)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Calls = append(d.Calls, slices.Clone(args))
	d.Stdin = append(d.Stdin, in)
	if d.Fail != "" {
		return "", Error(d.Fail)
	}
	var out strings.Builder
	err := d.handle(&out, args, in)
	return out.String(), err
}

// Did lists the calls as strings, in order.
func (d *Docker) Did() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.Calls))
	for i, c := range d.Calls {
		out[i] = strings.Join(c, " ")
	}
	return out
}

// Start puts a running container in place, as `tau start` would.
func (d *Docker) Start() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	d.State.Exists, d.State.Running = true, true
}

// AddSession puts a tmux session in place for user.
func (d *Docker) AddSession(user, name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	d.State.Sessions[user] = append(d.State.Sessions[user], Session{Name: name, Created: d.now().Unix()})
}

func (d *Docker) now() time.Time {
	if d.Now == nil {
		return time.Now()
	}
	return d.Now()
}

func (d *Docker) init() {
	if d.State.Mounts == nil {
		d.State.Mounts = map[string]string{}
	}
	if d.State.Sessions == nil {
		d.State.Sessions = map[string][]Session{}
	}
	if d.State.Env == nil {
		d.State.Env = map[string]map[string]string{}
	}
}

func (d *Docker) handle(out io.Writer, args []string, stdin string) error {
	d.init()
	st := &d.State
	switch {
	case len(args) >= 4 && args[0] == "container" && args[1] == "inspect" && args[2] == "-f":
		if !st.Exists {
			return Error("Error: No such container: " + args[4])
		}
		fmt.Fprintln(out, st.Running)
	case len(args) == 3 && args[0] == "container" && args[1] == "inspect":
		if !st.Exists {
			return Error("Error: No such container: " + args[2])
		}
		d.inspect(out)
	case len(args) >= 2 && args[0] == "image" && args[1] == "inspect":
		if st.ImageLabel == "" {
			return Error("Error: No such image: " + args[len(args)-1])
		}
		fmt.Fprintln(out, st.ImageLabel)
	case args[0] == "build":
		io.WriteString(out, d.BuildLog)
		if i := slices.Index(args, "--label"); i >= 0 {
			_, st.ImageLabel, _ = strings.Cut(args[i+1], "=")
		}
	case args[0] == "rm":
		*st = State{ImageLabel: st.ImageLabel}
		d.init()
	case args[0] == "run":
		st.Exists, st.Running = true, true
		for i, a := range args {
			if a == "-v" {
				parts := strings.SplitN(args[i+1], ":", 3)
				st.Mounts[parts[1]] = parts[0]
			}
		}
	case args[0] == "exec":
		return d.exec(out, args[1:], stdin)
	}
	return nil
}

func (d *Docker) inspect(out io.Writer) {
	type mount struct{ Source, Destination string }
	var mounts []mount
	for _, dest := range slices.Sorted(maps.Keys(d.State.Mounts)) {
		mounts = append(mounts, mount{d.State.Mounts[dest], dest})
	}
	json.NewEncoder(out).Encode([]map[string]any{{
		"Image":  "sha256:fake",
		"State":  map[string]any{"Running": d.State.Running, "StartedAt": "0001-01-01T00:00:00Z"},
		"Config": map[string]any{"Env": []string{"TAU_PORTS=8400-8409"}},
		"Mounts": mounts,
	}})
}

func (d *Docker) exec(out io.Writer, args []string, stdin string) error {
	user := "root"
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-u":
			user = args[1]
			args = args[2:]
		case "-e", "-w", "--env-file":
			args = args[2:]
		default:
			args = args[1:]
		}
	}
	if !d.State.Running {
		return Error("Error response from daemon: container is not running")
	}
	argv := args[1:]
	switch argv[0] {
	case "tmux":
		return d.tmuxList(out, user, argv[5:], stdin)
	case "sh":
		if len(argv) > 2 && strings.Contains(argv[2], "list-sessions") {
			for _, s := range d.State.Sessions[user] {
				fmt.Fprintf(out, "@@@%s|%d|%d|%s\n%s\n", s.Name, s.Created, s.Created, s.EffortFrom, d.screen(s.Name))
			}
		}
	case "tau-proxy":
		if argv[1] == "up" {
			return Error("not running")
		}
	}
	return nil
}

// tmuxList runs a command list, split on ";" as tmux does. `source-file -`
// runs each line of stdin as a command.
func (d *Docker) tmuxList(out io.Writer, user string, argv []string, stdin string) error {
	for cmd := range strings.SplitSeq(strings.Join(argv, "\x00"), "\x00;\x00") {
		words := strings.Split(cmd, "\x00")
		if len(words) == 2 && words[0] == "source-file" && words[1] == "-" {
			for line := range strings.Lines(stdin) {
				if err := d.tmux(out, user, unquote(strings.TrimSpace(line))); err != nil {
					return err
				}
			}
			continue
		}
		if err := d.tmux(out, user, words); err != nil {
			return err
		}
	}
	return nil
}

// unquote splits a line into words as tmux and sh do for single quotes and
// backslashes.
func unquote(line string) []string {
	var words []string
	var w strings.Builder
	inWord, quoted := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quoted && c == '\'':
			quoted = false
		case quoted:
			w.WriteByte(c)
		case c == '\'':
			quoted, inWord = true, true
		case c == '\\' && i+1 < len(line):
			i++
			w.WriteByte(line[i])
			inWord = true
		case c == ' ':
			if inWord {
				words = append(words, w.String())
				w.Reset()
				inWord = false
			}
		default:
			w.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, w.String())
	}
	return words
}

func (d *Docker) tmux(out io.Writer, user string, argv []string) error {
	st := &d.State
	sessions := st.Sessions[user]
	find := func(target string) int {
		n := strings.TrimSuffix(strings.TrimPrefix(target, "="), ":")
		return slices.IndexFunc(sessions, func(s Session) bool { return s.Name == n })
	}
	switch argv[0] {
	case "has-session":
		if find(argv[2]) < 0 {
			return Error("can't find session")
		}
	case "new-session":
		st.Sessions[user] = append(sessions, Session{Name: argv[3], Created: d.now().Unix()})
	case "list-sessions":
		if len(sessions) == 0 {
			return Error("no server running")
		}
		for _, s := range sessions {
			fmt.Fprintf(out, "%s|%d|%d\n", s.Name, s.Created, s.Created)
		}
	case "kill-session":
		if i := find(argv[2]); i >= 0 {
			st.Sessions[user] = slices.Delete(sessions, i, i+1)
		}
	case "capture-pane":
		fmt.Fprintln(out, d.screen(strings.Trim(argv[4], "=:")))
	case "show-environment":
		v, ok := st.Env[user][argv[2]]
		if !ok {
			return Error("unknown variable")
		}
		fmt.Fprintf(out, "%s=%s\n", argv[2], v)
	case "set-environment":
		d.setEnv(user, argv[2:])
	}
	return nil
}

func (d *Docker) screen(session string) string {
	if s, ok := d.State.Screens[session]; ok {
		return s
	}
	return "screen of " + session
}

func (d *Docker) setEnv(user string, argv []string) {
	env := d.State.Env[user]
	if env == nil {
		env = map[string]string{}
		d.State.Env[user] = env
	}
	if argv[0] == "-u" || argv[0] == "-gu" {
		argv = argv[1:]
		if argv[0] == "--" {
			argv = argv[1:]
		}
		delete(env, argv[0])
		return
	}
	if argv[0] == "--" {
		argv = argv[1:]
	}
	env[argv[0]] = argv[1]
}
