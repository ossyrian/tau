package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/tui"
)

// newEffort makes the effort svc in the default profile, with two entries.
func newEffort(t *testing.T, h *harness) string {
	t.Helper()
	if code := h.app.Run([]string{"efforts", "new", "svc"}); code != 0 {
		t.Fatalf("efforts new: %s", h.err)
	}
	path := strings.TrimSpace(h.out.String())
	h.out.Reset()
	lines := `{"ts":"2026-12-10T09:00:00Z","session":"main","phase":"infra","decision":"one region \u001b[31mred\u001b[0m","evidence":"infra/main.tf:4","result":"applied"}` + "\n" +
		`{"ts":"2026-12-10T09:30:00Z","session":"main","phase":"code","decision":"new repo","evidence":"github.com/o/svc","result":"open"}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEffortsNewPrintsTheLogsPathAndListShowsIt(t *testing.T) {
	h := newHarness(t, "", "")
	path := newEffort(t, h)
	if filepath.Dir(path) != filepath.Join(h.home, "efforts") || !strings.HasSuffix(path, "-svc.jsonl") {
		t.Errorf("path %q", path)
	}
	if code := h.app.Run([]string{"efforts", "list"}); code != 0 {
		t.Fatal(h.err)
	}
	out := h.out.String()
	for _, want := range []string{"PROFILE", "NAME", "ENTRIES", "SESSIONS", "default", "svc", " 2 "} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
}

func TestEffortsShowIsATableOfTheLogWithoutEscapeSequences(t *testing.T) {
	h := newHarness(t, "", "")
	newEffort(t, h)
	if code := h.app.Run([]string{"efforts", "show", "svc"}); code != 0 {
		t.Fatal(h.err)
	}
	out := h.out.String()
	if strings.Contains(out, "\x1b") {
		t.Errorf("an agent's escape sequence reached the terminal: %q", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "#") || !strings.HasPrefix(lines[1], "1 ") || !strings.Contains(lines[2], "new repo") {
		t.Errorf("show:\n%s", out)
	}
}

func TestNewWithAnEffortStartsASessionThatWorksOnIt(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Start()
	newEffort(t, h)
	if code := h.app.Run([]string{"new", "main", "--effort", "svc"}); code != 0 {
		t.Fatal(h.err)
	}
	if data, _ := os.ReadFile(filepath.Join(h.home, ".effort", "main")); !strings.HasSuffix(strings.TrimSpace(string(data)), "-svc.jsonl") {
		t.Errorf("main works on %q", data)
	}
	if h.attaches() != 1 {
		t.Errorf("attached %d times", h.attaches())
	}
}

// TestNewWithAnUnknownEffortOffersCloseOnesOrANewOne: a choice of no effort
// starts no session.
func TestNewWithAnUnknownEffortOffersCloseOnesOrANewOne(t *testing.T) {
	cases := []struct {
		name    string
		choice  tui.EffortChoice
		worksOn string
	}{
		{"a close one", tui.EffortChoice{Name: "svc"}, "svc"},
		{"a new one", tui.EffortChoice{Name: "svx", New: true}, "svx"},
		{"cancelled", tui.EffortChoice{}, ""},
	}
	for _, c := range cases {
		h := newHarness(t, "", "")
		h.docker.Start()
		newEffort(t, h)
		var asked []string
		h.app.ChooseEffort = func(query string, matches []string) (tui.EffortChoice, error) {
			asked = append([]string{query}, matches...)
			return c.choice, nil
		}
		code := h.app.Run([]string{"new", "main", "--effort", "svx"})
		if !slices.Equal(asked, []string{"svx", "svc"}) {
			t.Errorf("%s: asked %v", c.name, asked)
		}
		data, _ := os.ReadFile(filepath.Join(h.home, ".effort", "main"))
		switch {
		case c.worksOn == "" && (code == 0 || len(h.docker.State.Sessions["pi"]) != 0):
			t.Errorf("%s: exit %d, sessions %v", c.name, code, h.docker.State.Sessions)
		case c.worksOn != "" && !strings.HasSuffix(strings.TrimSpace(string(data)), "-"+c.worksOn+".jsonl"):
			t.Errorf("%s: exit %d, main works on %q: %s", c.name, code, data, h.err)
		}
	}
}

func TestNewWithAnUnknownEffortOffAProgramSuggestsInstead(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Start()
	newEffort(t, h)
	h.app.Interactive = false
	h.app.ChooseEffort = func(string, []string) (tui.EffortChoice, error) {
		t.Error("asked without a terminal")
		return tui.EffortChoice{}, nil
	}
	if code := h.app.Run([]string{"new", "main", "--effort", "svx"}); code == 0 || !strings.Contains(h.err.String(), "svc") || !strings.Contains(h.err.String(), "tau efforts new svx") {
		t.Errorf("exit %d: %s", code, h.err)
	}
}

func TestOnlyTheUserActivatesAndDeactivatesASessionsEffort(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Start()
	h.docker.AddSession("pi", "main")
	newEffort(t, h)
	state := filepath.Join(h.home, ".effort", "main")
	if code := h.app.Run([]string{"efforts", "activate", "svc", "main"}); code != 0 {
		t.Fatal(h.err)
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("activate wrote nothing: %v", err)
	}
	if code := h.app.Run([]string{"efforts", "deactivate", "main"}); code != 0 {
		t.Fatal(h.err)
	}
	if _, err := os.Stat(state); err == nil {
		t.Error("deactivate left the state file")
	}
}

func TestKillingASessionEndsItsEffort(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Start()
	newEffort(t, h)
	h.app.Run([]string{"new", "main", "--effort", "svc"})
	if code := h.app.Run([]string{"kill", "main"}); code != 0 {
		t.Fatal(h.err)
	}
	if _, err := os.Stat(filepath.Join(h.home, ".effort", "main")); err == nil {
		t.Error("the killed session still works on svc")
	}
}

func TestEffortsFeedbackSendsTheNoteToTheSession(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Start()
	h.docker.AddSession("pi", "main")
	path := newEffort(t, h)
	before, _ := os.ReadFile(path)
	if code := h.app.Run([]string{"efforts", "feedback", "svc", "--lines", "1,2", "--to", "main", "use", "the", "template"}); code != 0 {
		t.Fatal(h.err)
	}
	var sent string
	for _, c := range h.docker.Calls {
		if slices.Contains(c, "send-keys") {
			sent = strings.Join(c, " ")
		}
	}
	if !strings.Contains(sent, "lines 1, 2 of ~/efforts/") || !strings.Contains(sent, ": use the template") {
		t.Errorf("sent %q", sent)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("feedback was written to the log")
	}
}
