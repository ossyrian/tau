package cmd

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// withSessions starts the container and gives the default profile a
// session called main, made two hours ago.
func withSessions(h *harness) {
	h.docker.Start()
	h.docker.Now = func() time.Time { return time.Now().Add(-2 * time.Hour) }
	h.docker.AddSession("pi", "main")
}

// attaches counts the terminals handed to a session.
func (h *harness) attaches() int {
	n := 0
	for _, c := range h.docker.Calls {
		if slices.Contains(c, "-it") && slices.Contains(c, "attach") {
			n++
		}
	}
	return n
}

func TestSessionNewVariants(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"sessions", "new"}, ""},
		{[]string{"sessions", "new", "foo"}, "foo"},
		{[]string{"sessions", "new", "--name", "foo"}, "foo"},
		{[]string{"sessions", "new", "--name=foo"}, "foo"},
	}
	for _, c := range cases {
		h := newHarness(t, "", "")
		h.docker.Start()
		if code := h.app.Run(c.args); code != 0 {
			t.Errorf("%v: exit %d: %s", c.args, code, h.err)
			continue
		}
		want := c.want
		if want == "" {
			want = h.docker.State.Sessions["pi"][0].Name
		}
		if h.out.String() != want+"\n" || h.attaches() != 1 || len(h.docker.State.Sessions["pi"]) != 1 {
			t.Errorf("%v: out %q attaches %d", c.args, h.out, h.attaches())
		}
	}
}

func TestSessionNewRejectsBadUsage(t *testing.T) {
	for _, args := range [][]string{
		{"sessions", "new", "--bogus"},
		{"sessions", "new", "a", "b"},
		{"sessions", "new", "--name"},
		{"sessions", "new", "--name", "a", "b"},
		{"sessions", "new", "--name", "a", "--name", "b"},
		{"sessions", "new", "foo", "--name", "bar"},
	} {
		h := newHarness(t, "", "")
		if code := h.app.Run(args); code != 1 {
			t.Errorf("%v: exit %d", args, code)
		}
		if len(h.docker.Calls) != 0 {
			t.Errorf("%v: reached docker", args)
		}
	}
}

func TestSessionList(t *testing.T) {
	h := newHarness(t, "", "")
	withSessions(h)
	if code := h.app.Run([]string{"sessions", "list"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	assertHasWords(t, rowOf(t, h.out.String(), "main"), "session", "default", "2", "hours", "ago")
	if code := h.app.Run([]string{"sessions", "list", "extra"}); code != 1 {
		t.Errorf("extra arg: %d", code)
	}
}

func TestSessionKillAndAttachTakeExactlyOneName(t *testing.T) {
	for _, sub := range []string{"kill", "attach"} {
		h := newHarness(t, "", "")
		withSessions(h)
		if code := h.app.Run([]string{"sessions", sub, "ma"}); code != 0 {
			t.Errorf("%s: exit %d: %s", sub, code, h.err)
		}
		for _, bad := range [][]string{{"sessions", sub}, {"sessions", sub, "a", "b"}} {
			if code := h.app.Run(bad); code != 1 {
				t.Errorf("%v: exit %d", bad, code)
			}
		}
	}
}

func TestSessionErrorsExitOne(t *testing.T) {
	h := newHarness(t, "", "")
	withSessions(h)
	if code := h.app.Run([]string{"sessions", "kill", "nope"}); code != 1 || !strings.Contains(h.err.String(), "no session matching") {
		t.Errorf("exit %d err %q", code, h.err)
	}
}

func TestSessionsNeedARunningContainer(t *testing.T) {
	for _, args := range [][]string{{"sessions", "list"}, {"new", "x"}, {"attach", "x"}, {"kill", "x"}, {"shell"}} {
		h := newHarness(t, "", "")
		if code := h.app.Run(args); code != 1 || !strings.Contains(h.err.String(), "tau start") {
			t.Errorf("%v: exit %d err %q", args, code, h.err)
		}
	}
}

func TestShellOpensZshInTheContainer(t *testing.T) {
	h := newHarness(t, "", "")
	withSessions(h)
	if code := h.app.Run([]string{"shell"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err)
	}
	if last := h.docker.Calls[len(h.docker.Calls)-1]; last[len(last)-1] != "umask 002 && exec zsh" {
		t.Errorf("ran %v", last)
	}
	if code := h.app.Run([]string{"shell", "extra"}); code != 1 {
		t.Errorf("extra arg: exit %d", code)
	}
}

func TestSessionCommandsWorkWithoutTheSessionsWord(t *testing.T) {
	for _, args := range [][]string{
		{"new", "foo"}, {"new", "--name", "foo"}, {"list"}, {"attach", "ma"}, {"kill", "ma"},
	} {
		viaSessions := append([]string{"sessions"}, args...)
		var got [2]string
		for i, a := range [][]string{args, viaSessions} {
			h := newHarness(t, "", "")
			withSessions(h)
			if code := h.app.Run(a); code != 0 {
				t.Fatalf("%v: exit %d: %s", a, code, h.err)
			}
			got[i] = h.out.String() + h.err.String()
		}
		if got[0] != got[1] {
			t.Errorf("%v: %q differs from the sessions form %q", args, got[0], got[1])
		}
	}
}

func TestSessionCommandsKeepTheirUsageChecksAtTheTopLevel(t *testing.T) {
	for _, args := range [][]string{{"attach"}, {"attach", "a", "b"}, {"kill"}, {"new", "a", "b"}, {"list", "extra"}} {
		h := newHarness(t, "", "")
		if code := h.app.Run(args); code != 1 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}
