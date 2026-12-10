package effort

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	day := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	return &Store{Dir: filepath.Join(dir, "efforts"), StateDir: filepath.Join(dir, ".effort"), Now: func() time.Time { return day }}
}

func appendLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewCreatesAnEmptyLogNamedByDateAndName(t *testing.T) {
	s := newStore(t)
	e, err := s.New("new-service")
	if err != nil {
		t.Fatal(err)
	}
	if e.File != "2026-12-10-new-service.jsonl" || e.Created != "2026-12-10" || e.Name != "new-service" {
		t.Errorf("got %+v", e)
	}
	if st, err := os.Stat(e.Path); err != nil || st.Size() != 0 || filepath.Dir(e.Path) != s.Dir {
		t.Errorf("log %s: %v", e.Path, err)
	}
}

func TestNewRefusesABadOrTakenName(t *testing.T) {
	s := newStore(t)
	for _, bad := range []string{"", "New", "a b", "../x", "-x", "x-", "a--b", "a.b"} {
		if _, err := s.New(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := s.New("svc"); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	if _, err := s.New("svc"); err == nil || !strings.Contains(err.Error(), "2026-12-10-svc.jsonl") {
		t.Errorf("a second effort of the same name on another day: %v", err)
	}
}

func TestListIsNewestFirstAndCountsEntries(t *testing.T) {
	s := newStore(t)
	old, _ := s.New("old")
	s.Now = func() time.Time { return time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC) }
	if _, err := s.New("fresh"); err != nil {
		t.Fatal(err)
	}
	appendLines(t, old.Path,
		`{"ts":"2026-12-10T09:02:00Z","session":"main","phase":"frame","decision":"a","evidence":"commit 1","result":"ok"}`,
		`{"ts":"2026-12-10T10:00:00Z","session":"main","phase":"frame","decision":"b","evidence":"commit 2","result":"ok"}`,
	)
	writeFile(t, filepath.Join(s.Dir, "notes.txt"), "not a log")
	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range list {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"fresh", "old"}) {
		t.Fatalf("names %v", names)
	}
	if list[1].Entries != 2 || !list[1].Last.Equal(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("old: %+v", list[1])
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

var (
	mainAt  = time.Unix(1700000000, 0)
	laterAt = time.Unix(1700000500, 0)
)

func TestActivateAssignsAnEffortToOneSessionUntilDeactivate(t *testing.T) {
	s := newStore(t)
	if _, ok, err := s.Of("main", mainAt); ok || err != nil {
		t.Fatalf("an effort before any: %v %v", ok, err)
	}
	if _, err := s.Activate("ghost", "main", mainAt); err == nil {
		t.Error("activated an effort that does not exist")
	}
	e, _ := s.New("svc")
	if _, err := s.Activate("svc", "main", mainAt); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Of("main", mainAt)
	if err != nil || !ok || got.Name != "svc" {
		t.Fatalf("main: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.Of("other", mainAt); ok {
		t.Error("another session got the effort too")
	}
	data, _ := os.ReadFile(filepath.Join(s.StateDir, "main"))
	if want := `{"log":"` + e.File + `","created":1700000000}`; strings.TrimSpace(string(data)) != want {
		t.Errorf("the session's state file holds %s, want %s", data, want)
	}
	list, _ := s.List()
	if !slices.Equal(list[0].Sessions, []string{"main"}) {
		t.Errorf("List gives the effort's sessions as %v", list[0].Sessions)
	}
	was, ok, err := s.Deactivate("main", mainAt)
	if err != nil || !ok || was.Name != "svc" {
		t.Errorf("deactivate %+v %v %v", was, ok, err)
	}
	if _, ok, _ := s.Of("main", mainAt); ok {
		t.Error("still active")
	}
	if _, ok, err := s.Deactivate("main", mainAt); ok || err != nil {
		t.Errorf("deactivating a session with none: %v %v", ok, err)
	}
	if list, _ := s.List(); len(list[0].Sessions) != 0 {
		t.Errorf("a deactivated session is listed on the effort: %v", list[0].Sessions)
	}
}

func TestADeactivatedSubagentInheritsNoEffortAndAForgottenOneDoes(t *testing.T) {
	s := newStore(t)
	s.New("svc")
	s.Activate("svc", "main", mainAt)
	chain := "main@1700000000"
	if got, _, _ := s.For("sa-1", laterAt, chain); got.Name != "svc" {
		t.Fatalf("sa-1 does not inherit: %q", got.Name)
	}
	s.Deactivate("sa-1", laterAt)
	if got, ok, _ := s.For("sa-1", laterAt, chain); ok {
		t.Errorf("a deactivated subagent still works on its spawner's effort %q", got.Name)
	}
	if got, _, _ := s.For("sa-1", laterAt.Add(time.Second), chain); got.Name != "svc" {
		t.Error("deactivating sa-1 reached a later session of the same name")
	}
	if err := s.Forget("sa-1"); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.For("sa-1", laterAt, chain); got.Name != "svc" {
		t.Errorf("a forgotten subagent does not inherit again: %q", got.Name)
	}
}

func TestAnAssignmentHoldsOnlyForTheSessionItWasMadeFor(t *testing.T) {
	s := newStore(t)
	s.New("svc")
	s.Activate("svc", "main", mainAt)
	if _, ok, _ := s.Of("main", laterAt); ok {
		t.Error("a later session named main, or another session renamed to main, took the effort")
	}
}

func TestASessionTakesTheNearestEffortInItsChain(t *testing.T) {
	s := newStore(t)
	s.New("svc")
	s.New("docs")
	s.Activate("svc", "main", mainAt)
	cases := []struct {
		name, session string
		created       time.Time
		chain, want   string
	}{
		{"its own", "main", mainAt, "", "svc"},
		{"its spawner's", "sa-1", laterAt, "main@1700000000", "svc"},
		{"two spawners up", "sa-2", laterAt, "sa-1@1700000500,main@1700000000", "svc"},
		{"a spawner that is gone", "sa-1", laterAt, "main@1699999999", ""},
		{"nothing in a broken chain", "sa-1", laterAt, "main,@1,../x@1,main@x", ""},
		{"none", "lone", laterAt, "", ""},
	}
	for _, c := range cases {
		got, ok, err := s.For(c.session, c.created, c.chain)
		if err != nil || ok != (c.want != "") || got.Name != c.want {
			t.Errorf("%s: %q %v %v, want %q", c.name, got.Name, ok, err, c.want)
		}
	}
	s.Activate("docs", "sa-1", laterAt)
	if got, _, _ := s.For("sa-1", laterAt, "main@1700000000"); got.Name != "docs" {
		t.Errorf("the user's own choice for sa-1 lost to its spawner's: %q", got.Name)
	}
}

func TestClearEndsEveryAssignment(t *testing.T) {
	s := newStore(t)
	s.New("svc")
	s.Activate("svc", "main", mainAt)
	s.Activate("svc", "other", laterAt)
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(); len(list[0].Sessions) != 0 {
		t.Errorf("sessions after Clear: %v", list[0].Sessions)
	}
	if err := (&Store{StateDir: filepath.Join(t.TempDir(), "none")}).Clear(); err != nil {
		t.Errorf("clearing a state directory that does not exist: %v", err)
	}
}

func TestASessionNameCannotClimbOutOfTheStateDirectory(t *testing.T) {
	s := newStore(t)
	s.New("svc")
	for _, bad := range []string{"", "../x", "a/b", ".hidden"} {
		if _, err := s.Activate("svc", bad, mainAt); err == nil {
			t.Errorf("session %q accepted", bad)
		}
	}
}

func TestAnEffortWhoseLogIsGoneIsNoSessionsEffort(t *testing.T) {
	s := newStore(t)
	e, _ := s.New("svc")
	s.Activate("svc", "main", mainAt)
	os.Remove(e.Path)
	if _, ok, err := s.Of("main", mainAt); ok || err != nil {
		t.Errorf("main: %v %v", ok, err)
	}
}

func TestMatchesRankExistingEffortsByFuzzyMatch(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"new-service", "billing-api", "docs"} {
		s.New(n)
	}
	got, err := s.Matches("newsvc")
	if err != nil || len(got) == 0 || got[0] != "new-service" {
		t.Errorf("matches %v %v", got, err)
	}
	if got, _ := s.Matches("zzz"); len(got) != 0 {
		t.Errorf("matches for nothing alike: %v", got)
	}
	if got, _ := s.Matches("bilinng-api"); len(got) != 1 || got[0] != "billing-api" {
		t.Errorf("a typo matches %v, want billing-api", got)
	}
	if got, _ := s.Matches("dcs"); len(got) != 1 || got[0] != "docs" {
		t.Errorf("a dropped letter matches %v", got)
	}
}

func TestReadKeepsEntriesAndPointsAtLinesThatAreNot(t *testing.T) {
	s := newStore(t)
	e, _ := s.New("svc")
	appendLines(t, e.Path,
		`{"ts":"2026-12-10T09:02:00Z","session":"main","session_id":"0193a","phase":"frame","decision":"counted the work","evidence":"commit 3a9f1c2","result":"5 open"}`,
		`not json`,
		``,
		`{"ts":"yesterday","session":"main","phase":"x","decision":"y","evidence":"z","result":"r"}`,
		`{"ts":"2026-12-10T09:40:00Z","session":"main","phase":"harness","decision":"took screenshots","evidence":"baseline/","result":"120 saved"}`,
	)
	log, err := s.Read("svc")
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 2 || log.Entries[1].Phase != "harness" {
		t.Errorf("entries %+v", log.Entries)
	}
	if log.Entries[0].SessionID != "0193a" {
		t.Errorf("session id %q", log.Entries[0].SessionID)
	}
	if log.Entries[0].Line != 1 || log.Entries[1].Line != 5 {
		t.Errorf("lines %d %d, want the line numbers in the file, 1 and 5", log.Entries[0].Line, log.Entries[1].Line)
	}
	if !slices.Equal(log.Bad, []int{2, 4}) {
		t.Errorf("bad lines %v, want 2 and 4 (a blank line is skipped)", log.Bad)
	}
}

func TestCellsHoldNoEscapeSequencesOrLineBreaks(t *testing.T) {
	e := Entry{
		TS: time.Date(2026, 12, 10, 9, 2, 0, 0, time.UTC), Session: "main",
		Phase: "frame", Decision: "red \x1b[31mtext\x1b[0m\nand\ta bell\a", Evidence: "\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", Result: "ok",
	}
	for _, c := range e.Cells(time.UTC) {
		if strings.ContainsAny(c, "\x1b\n\t\a\r") {
			t.Errorf("cell %q", c)
		}
	}
	if got := e.Cells(time.UTC); got[1] != "12-10 09:02" || got[2] != "main" || got[4] != "red text and a bell" || got[5] != "link" {
		t.Errorf("cells %q", got)
	}
}

func TestYAMLKeepsEveryFieldAndLineBreakButNoEscapeSequence(t *testing.T) {
	e := Entry{
		Line: 4, TS: time.Date(2026, 12, 10, 9, 2, 0, 0, time.UTC), Session: "main", SessionID: "a1",
		Phase: "frame", Decision: "red \x1b[31mtext\x1b[0m\nand a bell\a", Evidence: "ci/9", Result: "ok",
	}
	out, err := e.YAML(time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\x1b\a") {
		t.Errorf("an escape sequence or control character survived:\n%s", out)
	}
	var back []map[string]any
	if err := yaml.Unmarshal([]byte(out), &back); err != nil || len(back) != 1 {
		t.Fatalf("not a one-item YAML sequence: %v\n%s", err, out)
	}
	want := map[string]any{
		"line": 4, "ts": time.Date(2026, 12, 10, 9, 2, 0, 0, time.UTC), "session": "main", "session_id": "a1",
		"phase": "frame", "decision": "red text\nand a bell", "evidence": "ci/9", "result": "ok",
	}
	if !reflect.DeepEqual(back[0], want) {
		t.Errorf("read back %v\nwant %v", back[0], want)
	}
}

func TestFeedbackNamesTheLinesAndTheLogTheAgentCanRead(t *testing.T) {
	e := Effort{Name: "svc", File: "2026-12-10-svc.jsonl"}
	got := Feedback(e, []int{3, 5}, "wrong region:\nuse eu-west-1")
	want := "Feedback on effort svc, lines 3, 5 of ~/efforts/2026-12-10-svc.jsonl: wrong region: use eu-west-1"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := Feedback(e, []int{7}, "no"); !strings.Contains(got, "line 7 of") {
		t.Errorf("one line: %q", got)
	}
}
