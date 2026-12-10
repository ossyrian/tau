package cmd

import (
	"strings"
	"testing"
)

func TestLifecycleCommandsChangeTheContainer(t *testing.T) {
	h := newHarness(t, "", "")
	h.app.Pretty = false
	for _, step := range []struct {
		cmd, token string
		running    bool
	}{
		{"restart", "not-running", false},
		{"start", "started", true},
		{"start", "already-running", true},
		{"restart", "restarted", true},
		{"stop", "stopped", false},
		{"stop", "not-running", false},
	} {
		h.out.Reset()
		if code := h.app.Run([]string{step.cmd}); code != 0 || h.out.String() != step.token+"\n" || h.docker.State.Running != step.running {
			t.Errorf("%s: exit %d out %q running %v err %q", step.cmd, code, h.out, h.docker.State.Running, h.err)
		}
	}
}

func TestAFailedStartExitsOneWithDockersMessage(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Fail = "daemon down"
	if code := h.app.Run([]string{"start"}); code != 1 || !strings.Contains(h.err.String(), "daemon down") {
		t.Errorf("exit %d err %q", code, h.err)
	}
}
