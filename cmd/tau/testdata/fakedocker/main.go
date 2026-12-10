// Command fakedocker stands in for the docker CLI in the end-to-end test. It
// keeps dockertest's state in $FAKE_DOCKER_STATE and appends every call, with
// its stdin, to $FAKE_DOCKER_LOG.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ossyrian/tau/internal/dockertest"
)

func main() {
	d := &dockertest.Docker{}
	if data, err := os.ReadFile(os.Getenv("FAKE_DOCKER_STATE")); err == nil {
		if err := json.Unmarshal(data, &d.State); err != nil {
			panic(err)
		}
	}
	out, err := d.Exec(os.Stdin, os.Args[1:]...)
	logCall(os.Args[1:], d.Stdin[0])
	data, _ := json.Marshal(d.State)
	if err := os.WriteFile(os.Getenv("FAKE_DOCKER_STATE"), data, 0o644); err != nil {
		panic(err)
	}
	fmt.Print(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func logCall(args []string, stdin string) {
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
	if stdin != "" {
		fmt.Fprintf(f, "<<<\n%s\n>>>\n", stdin)
	}
}
