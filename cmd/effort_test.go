package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ossyrian/tau/internal/tui"
)

// newEffort makes the effort svc in the default profile, with two decided
// events, 11111111 and 22222222.
func newEffort(t *testing.T, h *harness) string {
	t.Helper()
	if code := h.app.Run([]string{"efforts", "new", "svc"}); code != 0 {
		t.Fatalf("efforts new: %s", h.err)
	}
	path := strings.TrimSpace(h.out.String())
	h.out.Reset()
	agent := `"type":"decided","actor":{"kind":"agent","session":"main","session_id":"a1"},`
	lines := `{"id":"11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T09:00:00Z",` + agent + `"phase":"infra","decision":"one region \u001b[31mred\u001b[0m","evidence":"svc:infra/main.tf:4","result":"applied"}` + "\n" +
		`{"id":"22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T09:30:00Z",` + agent + `"phase":"code","decision":"new repo","evidence":"github.com/o/svc","result":"open"}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// assignedLog is the log the default profile's session works on, from its
// state file, or "".
func assignedLog(t *testing.T, h *harness, session string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(h.home, ".effort", session))
	if err != nil {
		return ""
	}
	var a struct {
		Log string `json:"log"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		t.Fatalf("state file %s: %v", data, err)
	}
	return a.Log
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
	for _, want := range []string{"PROFILE", "NAME", "EVENTS", "SESSIONS", "default", "svc", " 2 "} {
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
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "ID") || !strings.HasPrefix(lines[1], "11111111 ") || !strings.Contains(lines[2], "new repo") {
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
	if got := assignedLog(t, h, "main"); !strings.HasSuffix(got, "-svc.jsonl") {
		t.Errorf("main works on %q", got)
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
		data := assignedLog(t, h, "main")
		switch {
		case c.worksOn == "" && (code == 0 || len(h.docker.State.Sessions["pi"]) != 0):
			t.Errorf("%s: exit %d, sessions %v", c.name, code, h.docker.State.Sessions)
		case c.worksOn != "" && !strings.HasSuffix(data, "-"+c.worksOn+".jsonl"):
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

func TestActivateAndDeactivateChooseASessionsEffort(t *testing.T) {
	h := newHarness(t, "", "")
	h.docker.Start()
	h.docker.AddSession("pi", "main")
	newEffort(t, h)
	if code := h.app.Run([]string{"efforts", "activate", "svc", "main"}); code != 0 {
		t.Fatal(h.err)
	}
	if got := assignedLog(t, h, "main"); !strings.HasSuffix(got, "-svc.jsonl") {
		t.Fatalf("activate: main works on %q", got)
	}
	if code := h.app.Run([]string{"efforts", "deactivate", "main"}); code != 0 {
		t.Fatal(h.err)
	}
	if got := assignedLog(t, h, "main"); got != "" {
		t.Errorf("deactivate: main still works on %q", got)
	}
}

func TestSessionListShowsEachSessionsEffort(t *testing.T) {
	h := newHarness(t, "", "")
	withSessions(h)
	h.docker.AddSession("pi", "spare")
	newEffort(t, h)
	h.app.Run([]string{"efforts", "activate", "svc", "main"})
	h.out.Reset()
	if code := h.app.Run([]string{"list"}); code != 0 {
		t.Fatal(h.err)
	}
	if !strings.Contains(strings.SplitN(h.out.String(), "\n", 2)[0], "EFFORT") {
		t.Errorf("no EFFORT column:\n%s", h.out)
	}
	assertHasWords(t, rowOf(t, h.out.String(), "main"), "svc")
	if slices.Contains(rowOf(t, h.out.String(), "spare"), "svc") {
		t.Errorf("spare shows main's effort:\n%s", h.out)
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
	if code := h.app.Run([]string{"efforts", "feedback", "svc", "--events", "1111,22222222", "--to", "main", "use", "the", "template"}); code != 0 {
		t.Fatal(h.err)
	}
	var sent string
	for _, c := range h.docker.Calls {
		if slices.Contains(c, "send-keys") {
			sent = strings.Join(c, " ")
		}
	}
	if !strings.Contains(sent, "events 11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f, 22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f of ~/efforts/") || !strings.Contains(sent, ": use the template") {
		t.Errorf("sent %q", sent)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("feedback was written to the log")
	}
}

func TestEffortsAnnotateAndCommentWriteToTheLog(t *testing.T) {
	h := newHarness(t, "", "")
	path := newEffort(t, h)
	h.env["USER"] = "reuben"
	runs := [][]string{
		{"efforts", "annotate", "svc", "1111", "bad"},
		{"efforts", "annotate", "svc", "2222", "neutral", "check", "phase", "6"},
		{"efforts", "comment", "svc", "ship", "it"},
	}
	for _, args := range runs {
		if code := h.app.Run(args); code != 0 {
			t.Fatalf("%v: %s", args, h.err)
		}
	}
	for _, bad := range [][]string{
		{"efforts", "annotate", "svc", "1111", "meh"},
		{"efforts", "annotate", "svc", "2222", "neutral"},
		{"efforts", "annotate", "svc", "9999", "good"},
	} {
		if code := h.app.Run(bad); code == 0 {
			t.Errorf("%v succeeded", bad)
		}
	}
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 5 {
		t.Fatalf("log:\n%s", data)
	}
	for i, want := range []string{
		`"type":"annotated","actor":{"kind":"human","user":"reuben"},"event":"11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f","verdict":"bad","comment":""}`,
		`"event":"22222222-0b4d-4c1a-9e2f-7a6b5c4d3e2f","verdict":null,"comment":"check phase 6"}`,
		`"type":"commented","actor":{"kind":"human","user":"reuben"},"comment":"ship it"}`,
	} {
		if !strings.Contains(lines[2+i], want) {
			t.Errorf("line %d is %s\nwant it to hold %s", 3+i, lines[2+i], want)
		}
	}
}

func TestEffortsMigrateTypesAnOldLog(t *testing.T) {
	h := newHarness(t, "", "")
	path := newEffort(t, h)
	old := `{"ts":"2026-12-10T09:00:00Z","session":"main","session_id":"a1","phase":"infra","decision":"one region","evidence":"svc:main.tf:4","result":"applied"}` + "\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := h.app.Run([]string{"efforts", "migrate", "svc"}); code != 0 {
		t.Fatal(h.err)
	}
	if _, err := os.Stat(path + ".pre-migrate"); err != nil {
		t.Errorf("no backup: %v", err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"type":"decided"`) {
		t.Errorf("log %s", data)
	}
}

func TestEffortsShowAndAnnotateSayWhichDecisionSupersededAnother(t *testing.T) {
	h := newHarness(t, "", "")
	path := newEffort(t, h)
	h.env["USER"] = "reuben"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"id":"33333333-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T10:00:00Z","type":"decided","actor":{"kind":"agent","session":"main","session_id":"a1"},"phase":"infra","decision":"two regions","evidence":"o/svc@ce4efb1cd7","result":"applied","supersedes":["11111111-0b4d-4c1a-9e2f-7a6b5c4d3e2f"]}` + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	if code := h.app.Run([]string{"efforts", "show", "svc"}); code != 0 {
		t.Fatalf("show: %s", h.err)
	}
	for _, want := range []string{"SUPERSEDED BY", "33333333"} {
		if !strings.Contains(h.out.String(), want) {
			t.Errorf("show lacks %q:\n%s", want, h.out)
		}
	}
	if code := h.app.Run([]string{"efforts", "annotate", "svc", "1111", "bad"}); code != 0 {
		t.Fatalf("annotate: %s", h.err)
	}
	if !strings.Contains(h.err.String(), "event 11111111 no longer holds: event 33333333 superseded it") {
		t.Errorf("annotating a superseded decision does not say so:\n%s", h.err)
	}
}
