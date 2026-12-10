// Command fakedocker stands in for the docker CLI in the end-to-end test. It
// keeps the container, image and tmux state in $FAKE_DOCKER_STATE and appends
// every call, with its stdin, to $FAKE_DOCKER_LOG.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

type tmuxSession struct {
	Name    string
	Created int64
}

type state struct {
	Exists, Running bool
	Mounts          map[string]string
	ImageLabel      string
	Sessions        map[string][]tmuxSession
	Env             map[string]map[string]string
}

func main() {
	args := os.Args[1:]
	stdin, _ := io.ReadAll(os.Stdin)
	logCall(args, stdin)
	st := load()
	code := handle(st, args, stdin)
	save(st)
	os.Exit(code)
}

func logCall(args []string, stdin []byte) {
	f, err := os.OpenFile(os.Getenv("FAKE_DOCKER_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = strconv.Quote(a)
	}
	fmt.Fprintf(f, "docker %s\n", strings.Join(quoted, " "))
	if len(stdin) > 0 {
		fmt.Fprintf(f, "<<<\n%s\n>>>\n", stdin)
	}
}

func load() *state {
	st := &state{Mounts: map[string]string{}, Sessions: map[string][]tmuxSession{}, Env: map[string]map[string]string{}}
	data, err := os.ReadFile(os.Getenv("FAKE_DOCKER_STATE"))
	if err == nil {
		if err := json.Unmarshal(data, st); err != nil {
			panic(err)
		}
	}
	return st
}

func save(st *state) {
	data, err := json.Marshal(st)
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(os.Getenv("FAKE_DOCKER_STATE"), data, 0o644); err != nil {
		panic(err)
	}
}

func fail(msg string) int {
	fmt.Fprintln(os.Stderr, msg)
	return 1
}

func handle(st *state, args []string, stdin []byte) int {
	switch {
	case len(args) >= 4 && args[0] == "container" && args[1] == "inspect" && args[2] == "-f":
		if !st.Exists {
			return fail("Error: No such container: " + args[4])
		}
		fmt.Println(st.Running)
		return 0
	case len(args) == 3 && args[0] == "container" && args[1] == "inspect":
		if !st.Exists {
			return fail("Error: No such container: " + args[2])
		}
		return inspect(st)
	case len(args) >= 2 && args[0] == "image" && args[1] == "inspect":
		if st.ImageLabel == "" {
			return fail("Error: No such image: " + args[len(args)-1])
		}
		fmt.Println(st.ImageLabel)
		return 0
	case args[0] == "build":
		if i := slices.Index(args, "--label"); i >= 0 {
			_, st.ImageLabel, _ = strings.Cut(args[i+1], "=")
		}
		return 0
	case args[0] == "rm":
		st.Exists, st.Running = false, false
		st.Mounts, st.Sessions, st.Env = map[string]string{}, map[string][]tmuxSession{}, map[string]map[string]string{}
		return 0
	case args[0] == "run":
		st.Exists, st.Running = true, true
		for i, a := range args {
			if a == "-v" {
				parts := strings.SplitN(args[i+1], ":", 3)
				st.Mounts[parts[1]] = parts[0]
			}
		}
		return 0
	case args[0] == "exec":
		return execIn(st, args[1:], stdin)
	}
	return 0
}

func inspect(st *state) int {
	type mount struct{ Source, Destination string }
	var mounts []mount
	for _, d := range slices.Sorted(func(yield func(string) bool) {
		for k := range st.Mounts {
			if !yield(k) {
				return
			}
		}
	}) {
		mounts = append(mounts, mount{st.Mounts[d], d})
	}
	doc := []map[string]any{{
		"Image":  "sha256:fake",
		"State":  map[string]any{"Running": st.Running, "StartedAt": "0001-01-01T00:00:00Z"},
		"Config": map[string]any{"Env": []string{"TAU_PORTS=8400-8409"}},
		"Mounts": mounts,
	}}
	return printJSON(doc)
}

func printJSON(v any) int {
	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		panic(err)
	}
	return 0
}

func execIn(st *state, args []string, stdin []byte) int {
	user := "root"
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-u":
			user = args[1]
			args = args[2:]
		case "-e", "-w":
			args = args[2:]
		default:
			args = args[1:]
		}
	}
	if !st.Running {
		return fail("Error response from daemon: container is not running")
	}
	argv := args[1:]
	switch argv[0] {
	case "tmux":
		return tmux(st, user, argv[5:])
	case "sh":
		if len(argv) > 2 && strings.Contains(argv[2], "capture-pane") {
			for _, name := range argv[4:] {
				fmt.Printf("@@@%s\nscreen of %s\n", name, name)
			}
		}
		return 0
	case "tau-proxy":
		if argv[1] == "up" {
			return fail("not running")
		}
	}
	return 0
}

func tmux(st *state, user string, argv []string) int {
	sessions := st.Sessions[user]
	find := func(target string) int {
		name := strings.TrimSuffix(strings.TrimPrefix(target, "="), ":")
		return slices.IndexFunc(sessions, func(s tmuxSession) bool { return s.Name == name })
	}
	switch argv[0] {
	case "has-session":
		if find(argv[2]) < 0 {
			return fail("can't find session")
		}
	case "new-session":
		st.Sessions[user] = append(sessions, tmuxSession{argv[3], time.Now().Unix()})
	case "list-sessions":
		if len(sessions) == 0 {
			return fail("no server running")
		}
		for _, s := range sessions {
			fmt.Printf("%s|%d|%d\n", s.Name, s.Created, s.Created)
		}
	case "kill-session":
		if i := find(argv[2]); i >= 0 {
			st.Sessions[user] = slices.Delete(sessions, i, i+1)
		}
	case "capture-pane":
		fmt.Printf("screen of %s\n", strings.Trim(argv[4], "=:"))
	case "show-environment":
		v, ok := st.Env[user][argv[2]]
		if !ok {
			return fail("unknown variable")
		}
		fmt.Printf("%s=%s\n", argv[2], v)
	case "set-environment":
		return setEnv(st, user, argv[2:])
	}
	return 0
}

func setEnv(st *state, user string, argv []string) int {
	if st.Env[user] == nil {
		st.Env[user] = map[string]string{}
	}
	if argv[0] == "-u" {
		delete(st.Env[user], argv[1])
		return 0
	}
	if argv[0] == "--" {
		argv = argv[1:]
	}
	st.Env[user][argv[0]] = argv[1]
	return 0
}
