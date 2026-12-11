package effort

import (
	"cmp"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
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

func TestListIsNewestFirstAndCountsEvents(t *testing.T) {
	s := newStore(t)
	old, _ := s.New("old")
	s.Now = func() time.Time { return time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC) }
	if _, err := s.New("fresh"); err != nil {
		t.Fatal(err)
	}
	appendLines(t, old.Path, decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "a"), decidedLine("bbbb2222", "2026-12-10T10:00:00Z", "b"))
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
	if list[1].Events != 2 || !list[1].Last.Equal(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)) {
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

// decidedLine is a decided event, as a line of a log, whose id starts with
// prefix, that supersedes the decisions whose ids start with supersedes.
func decidedLine(prefix, ts, decision string, supersedes ...string) string {
	ids := make([]string, len(supersedes))
	for i, p := range supersedes {
		ids[i] = `"` + fullID(p) + `"`
	}
	return `{"id":"` + fullID(prefix) + `","ts":"` + ts + `","type":"decided",` +
		`"actor":{"kind":"agent","session":"main","session_id":"a1"},"phase":"frame","decision":"` + decision +
		`","rejected":"two frames","reason":"one fits the screen","evidence":"fabric:ui/frame.go:12","result":"ok","supersedes":[` + strings.Join(ids, ",") + `]}`
}

// fullID is the id of a test event whose id starts with prefix.
func fullID(prefix string) string { return prefix + "-0b4d-4c1a-9e2f-7a6b5c4d3e2f" }

func TestReadKeepsEventsAndPointsAtLinesThatAreNot(t *testing.T) {
	s := newStore(t)
	e, _ := s.New("svc")
	appendLines(t, e.Path,
		decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "counted the work"),
		`not json`,
		``,
		`{"ts":"2026-12-10T09:02:00Z","session":"main","phase":"x","decision":"y","evidence":"z","result":"r"}`,
		decidedLine("bbbb2222", "2026-12-10T09:40:00Z", "took screenshots"),
	)
	log, err := s.Read("svc")
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Events) != 2 || log.Events[1].Decision != "took screenshots" || log.Events[0].Actor.SessionID != "a1" {
		t.Errorf("events %+v", log.Events)
	}
	if !slices.Equal(log.Bad, []int{2, 4}) {
		t.Errorf("bad lines %v, want 2 and 4: a line with no type is not an event, and a blank line is skipped", log.Bad)
	}
}

func TestAnEventIsReadOnlyWhenFullyFormed(t *testing.T) {
	const annotation = `{"id":"cccc3333-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T10:00:00Z","type":"annotated","actor":{"kind":"human","user":"reuben"},"event":"aaaa1111-0b4d-4c1a-9e2f-7a6b5c4d3e2f","verdict":"bad","comment":""}`
	cases := []struct {
		name, line string
		ok         bool
	}{
		{"a decision", decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), true},
		{"a decision that supersedes two", decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x", "bbbb2222", "cccc3333"), true},
		{"a decision from before supersedes", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `,"supersedes":[]`, "", 1), true},
		{"a decision from before rejected and reason", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `"rejected":"two frames","reason":"one fits the screen",`, "", 1), true},
		{"a decision with no reason", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `"reason":"one fits the screen"`, `"reason":""`, 1), true},
		{"a decision that supersedes null", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `[]`, "null", 1), false},
		{"a decision that supersedes a string", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `[]`, `"bbbb2222"`, 1), false},
		{"a decision that supersedes one twice", decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x", "bbbb2222", "bbbb2222"), false},
		{"a decision that supersedes itself", decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x", "aaaa1111"), false},
		{"an annotation with supersedes", strings.Replace(annotation, `"comment":""`, `"comment":"","supersedes":[]`, 1), false},
		{"a bad annotation with no comment", annotation, true},
		{"a neutral annotation with a comment", strings.Replace(strings.Replace(annotation, `"bad"`, "null", 1), `"comment":""`, `"comment":"see the diff"`, 1), true},
		{"a comment", `{"id":"dddd4444-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T10:00:00Z","type":"commented","actor":{"kind":"human","user":"reuben"},"comment":"ship it"}`, true},
		{"a neutral annotation with no comment", strings.Replace(annotation, `"bad"`, "null", 1), false},
		{"a verdict out of the taxonomy", strings.Replace(annotation, `"bad"`, `"meh"`, 1), false},
		{"an annotation with no verdict", strings.Replace(annotation, `"verdict":"bad",`, "", 1), false},
		{"a decision with a field missing", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `,"result":"ok"`, "", 1), false},
		{"a decision with an extra field", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `"result":"ok"`, `"result":"ok","why":"because"`, 1), false},
		{"a decision with an empty field", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `"result":"ok"`, `"result":""`, 1), false},
		{"a decision by a human", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `"kind":"agent"`, `"kind":"human"`, 1), false},
		{"an annotation by an agent", strings.Replace(annotation, `{"kind":"human","user":"reuben"}`, `{"kind":"agent","session":"main","session_id":"a1"}`, 1), false},
		{"an unknown type", strings.Replace(decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x"), `"decided"`, `"guessed"`, 1), false},
	}
	for _, c := range cases {
		var e Event
		err := json.Unmarshal([]byte(c.line), &e)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestAnEventWritesBackAsItWasRead(t *testing.T) {
	for _, line := range []string{
		decidedLine("aaaa1111", "2026-12-10T09:02:00.125Z", "x"),
		`{"id":"cccc3333-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T10:00:00Z","type":"annotated","actor":{"kind":"human","user":"reuben"},"event":"aaaa1111-0b4d-4c1a-9e2f-7a6b5c4d3e2f","verdict":null,"comment":"why?"}`,
	} {
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if out, err := json.Marshal(e); err != nil || string(out) != line {
			t.Errorf("wrote back %s, %v\nread       %s", out, err, line)
		}
	}
}

func TestADecisionFromBeforeLaterFieldsWritesBackWithThemEmpty(t *testing.T) {
	line := decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "x")
	old := strings.NewReplacer(`,"supersedes":[]`, "", `"rejected":"two frames","reason":"one fits the screen",`, "").Replace(line)
	want := strings.Replace(line, `"rejected":"two frames","reason":"one fits the screen"`, `"rejected":"","reason":""`, 1)
	var e Event
	if err := json.Unmarshal([]byte(old), &e); err != nil {
		t.Fatal(err)
	}
	if out, err := json.Marshal(e); err != nil || string(out) != want {
		t.Errorf("wrote back %s, %v; want %s", out, err, want)
	}
}

func TestALogLinksEachDecisionToTheOneThatSupersededIt(t *testing.T) {
	s := newStore(t)
	e, _ := s.New("svc")
	appendLines(t, e.Path,
		decidedLine("aaaa1111", "2026-12-10T09:00:00Z", "one region"),
		decidedLine("bbbb2222", "2026-12-10T09:10:00Z", "two regions", "aaaa1111"),
		decidedLine("cccc3333", "2026-12-10T09:20:00Z", "three regions", "aaaa1111", "ffff9999"),
		`{"id":"dddd4444-0b4d-4c1a-9e2f-7a6b5c4d3e2f","ts":"2026-12-10T10:00:00Z","type":"annotated","actor":{"kind":"human","user":"reuben"},"event":"`+fullID("bbbb2222")+`","verdict":"bad","comment":""}`,
		decidedLine("eeee5555", "2026-12-10T10:10:00Z", "no, one region", "dddd4444"),
	)
	log, err := s.Read("svc")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"aaaa1111": "bbbb2222"}
	for _, prefix := range []string{"aaaa1111", "bbbb2222", "cccc3333", "dddd4444", "eeee5555"} {
		by, ok := log.SupersededBy(fullID(prefix))
		if wantBy, wantOK := want[prefix]; ok != wantOK || (ok && by != fullID(wantBy)) {
			t.Errorf("%s superseded by %q, %v; want %q: the first decision to name an earlier decision supersedes it, and an annotation cannot be superseded", prefix, by, ok, wantBy)
		}
	}
	if got := log.Columns(); got[len(got)-1] != "SUPERSEDED BY" {
		t.Errorf("columns %v end without SUPERSEDED BY", got)
	}
	for i, want := range []string{"bbbb2222", "", "", "", ""} {
		if c := log.Cells(log.Events[i], time.UTC); c[len(c)-1] != want {
			t.Errorf("event %d superseded by %q, want %q", i, c[len(c)-1], want)
		}
	}
}

func TestALogWithNoSupersessionHasNoSupersededByColumn(t *testing.T) {
	s := newStore(t)
	e, _ := s.New("svc")
	appendLines(t, e.Path, decidedLine("aaaa1111", "2026-12-10T09:00:00Z", "one region"))
	log, err := s.Read("svc")
	if err != nil {
		t.Fatal(err)
	}
	if got := log.Columns(); !slices.Equal(got, Columns) || len(log.Cells(log.Events[0], time.UTC)) != len(Columns) {
		t.Errorf("columns %v, want %v", got, Columns)
	}
}

// TestTheTaxonomyMatchesTheExtensions checks that this package reads and
// writes the events that core.ts defines.
func TestTheTaxonomyMatchesTheExtensions(t *testing.T) {
	core, err := filepath.Abs("../../pi-config/agent/extensions/efforts/core.ts")
	if err != nil {
		t.Fatal(err)
	}
	script := `const m = await import(require("node:url").pathToFileURL(process.argv[1]));
		const decided = m.decidedEvent({ phase: "infra", decision: "one region", rejected: "two regions", reason: "the SLA allows 4h down", evidence: "svc:main.tf:4", result: "applied", supersedes: ["3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f"] }, { session: "main", sessionId: "a1" }, new Date("2026-12-10T09:00:00.125Z"));
		console.log(JSON.stringify({ taxonomy: m.TAXONOMY, decided }))`
	out, err := exec.Command("node", "--input-type=commonjs", "-e", "(async () => { "+script+" })()", core).Output()
	if err != nil {
		t.Fatalf("node reads core.ts: %v", err)
	}
	var fromTS struct {
		Taxonomy struct {
			Envelope []string             `json:"envelope"`
			Actors   map[string][]string  `json:"actors"`
			Events   map[string]eventSpec `json:"events"`
			Verdicts []*string            `json:"verdicts"`
		} `json:"taxonomy"`
		Decided string `json:"decided"`
	}
	if err := json.Unmarshal(out, &fromTS); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var decided Event
	if err := json.Unmarshal([]byte(fromTS.Decided), &decided); err != nil {
		t.Errorf("Go cannot read the decided event effort_log writes: %v\n%s", err, fromTS.Decided)
	} else if back, _ := json.Marshal(decided); string(back) != fromTS.Decided {
		t.Errorf("Go writes the event back as\n%s\nnot\n%s", back, fromTS.Decided)
	}
	got := fromTS.Taxonomy
	var vs []string
	for _, v := range got.Verdicts {
		vs = append(vs, cmp.Or(ptrValue(v), Neutral))
	}
	if !slices.Equal(got.Envelope, envelope) || !reflect.DeepEqual(got.Actors, actorFields) || !reflect.DeepEqual(got.Events, eventSpecs) || !slices.Equal(vs, verdicts) {
		t.Errorf("core.ts has %+v\nGo has envelope %v, actors %v, events %v, verdicts %q", got, envelope, actorFields, eventSpecs, verdicts)
	}
}

func ptrValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestAnnotateAndCommentAppendTheUsersEvents(t *testing.T) {
	s := newStore(t)
	s.User = "reuben"
	e, _ := s.New("svc")
	appendLines(t, e.Path, decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "a"), decidedLine("aaab2222", "2026-12-10T09:03:00Z", "b"))
	if _, err := s.Annotate("svc", "aaa", Good, ""); err == nil || !strings.Contains(err.Error(), "at least 4") {
		t.Errorf("a ref too short: %v", err)
	}
	if _, err := s.Annotate("svc", "aaaa", Good, ""); err != nil {
		t.Errorf("a ref that names one event: %v", err)
	}
	if _, err := s.Annotate("svc", "aaa", Good, ""); err == nil {
		t.Error("annotated with a ref that names two events")
	}
	if _, err := s.Annotate("svc", "ffff", Bad, ""); err == nil || !strings.Contains(err.Error(), "no event ffff") {
		t.Errorf("a ref that names none: %v", err)
	}
	if _, err := s.Annotate("svc", "aaab", Neutral, " "); err == nil {
		t.Error("a neutral annotation with no comment")
	}
	if _, err := s.Annotate("svc", "aaab", "meh", "x"); err == nil {
		t.Error("a verdict out of the taxonomy")
	}
	got, err := s.Annotate("svc", "aaab2222-0b4d-4c1a-9e2f-7a6b5c4d3e2f", Neutral, "check phase 6")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Comment("svc", ""); err == nil {
		t.Error("an empty comment")
	}
	if _, err := s.Comment("svc", "ship it"); err != nil {
		t.Fatal(err)
	}
	log, err := s.Read("svc")
	if err != nil || len(log.Bad) != 0 || len(log.Events) != 5 {
		t.Fatalf("log %+v %v", log, err)
	}
	ann, com := log.Events[3], log.Events[4]
	if ann.ID != got.ID || ann.Type != Annotated || ann.Event != log.Events[1].ID || ann.Verdict != Neutral || ann.Comment != "check phase 6" {
		t.Errorf("annotation %+v", ann)
	}
	if ann.Actor != (Actor{Kind: Human, User: "reuben"}) || !ann.TS.Equal(s.Now()) {
		t.Errorf("annotation stamped %+v at %v", ann.Actor, ann.TS)
	}
	if com.Type != Commented || com.Comment != "ship it" || com.ID == ann.ID {
		t.Errorf("comment %+v", com)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(ann.ID) {
		t.Errorf("id %q is not a UUID v4", ann.ID)
	}
}

func TestMigrateTypesTheOldLinesOnce(t *testing.T) {
	s := newStore(t)
	e, _ := s.New("svc")
	appendLines(t, e.Path,
		`{"ts":"2026-12-10T09:48:01.125Z","session":"replay","session_id":"01a2","phase":"restack","decision":"rebase","evidence":"o/fabric#3810","result":"open"}`,
		`{"ts":"2026-12-10T09:49:00Z","session":"sa-1","session_id":"b2","phase":"start","decision":"picked up the log","evidence":"session sa-1 (b2)","result":"rows by other sessions"}`,
		`{"ts":"2026-12-10T09:50:04Z","session":"sa-1","session_id":"b2","phase":"restack","decision":"supersede","evidence":"line 1, fabric@0138942","result":"ok"}`,
	)
	m, err := s.Migrate("svc")
	if err != nil {
		t.Fatal(err)
	}
	if m.Decisions != 2 || m.Starts != 1 {
		t.Errorf("migrated %+v", m)
	}
	if old, _ := os.ReadFile(m.Backup); !strings.Contains(string(old), `"phase":"start"`) {
		t.Errorf("the backup %s does not hold the old log", m.Backup)
	}
	log, _ := s.Read("svc")
	if len(log.Bad) != 0 || len(log.Events) != 2 {
		t.Fatalf("log %+v", log)
	}
	first, second := log.Events[0], log.Events[1]
	if first.Actor != (Actor{Kind: Agent, Session: "replay", SessionID: "01a2"}) || first.Decision != "rebase" || !first.TS.Equal(time.Date(2026, 12, 10, 9, 48, 1, 125e6, time.UTC)) {
		t.Errorf("first %+v", first)
	}
	if second.Evidence != "event "+first.ID+", fabric@0138942" {
		t.Errorf("line 1 became %q", second.Evidence)
	}
	again, err := s.Migrate("svc")
	if err != nil || again != (Migrated{}) {
		t.Errorf("a second migration did %+v, %v", again, err)
	}
	if after, _ := s.Read("svc"); after.Events[0].ID != first.ID {
		t.Error("a second migration changed the ids")
	}
}

func TestMigrateRefusesALineItCannotRead(t *testing.T) {
	s := newStore(t)
	e, _ := s.New("svc")
	appendLines(t, e.Path, decidedLine("aaaa1111", "2026-12-10T09:02:00Z", "a"), "not json")
	if _, err := s.Migrate("svc"); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("migrated a log with a broken line: %v", err)
	}
}

func TestCellsHoldNoEscapeSequencesOrLineBreaks(t *testing.T) {
	e := Event{
		ID: "3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f", TS: time.Date(2026, 12, 10, 9, 2, 0, 0, time.UTC), Type: Decided,
		Actor: Actor{Kind: Agent, Session: "main", SessionID: "a1"},
		Phase: "frame", Decision: "red \x1b[31mtext\x1b[0m\nand\ta bell\a", Evidence: "\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", Result: "ok",
	}
	got := e.Cells(time.UTC)
	for _, c := range got {
		if strings.ContainsAny(c, "\x1b\n\t\a\r") {
			t.Errorf("cell %q", c)
		}
	}
	want := []string{"3f9c2a1e", "12-10 09:02", "main", "decided", "frame", "red text and a bell", "link", "ok"}
	if !slices.Equal(got, want) {
		t.Errorf("cells %q\nwant  %q", got, want)
	}
}

func TestCellsShowAnAnnotationsVerdictAndTarget(t *testing.T) {
	e := Event{
		ID: "b81d07c4-0b4d-4c1a-9e2f-7a6b5c4d3e2f", TS: time.Date(2026, 12, 10, 9, 2, 0, 0, time.UTC), Type: Annotated,
		Actor: Actor{Kind: Human, User: "reuben"}, Event: "3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f",
	}
	cases := []struct{ verdict, comment, want string }{
		{Bad, "", "bad"},
		{Good, "right call", "good: right call"},
		{Neutral, "check it", "neutral: check it"},
	}
	for _, c := range cases {
		e.Verdict, e.Comment = c.verdict, c.comment
		got := e.Cells(time.UTC)
		if got[2] != "reuben" || got[3] != Annotated || got[5] != c.want || got[6] != "event 3f9c2a1e" {
			t.Errorf("cells %q", got)
		}
	}
}

func TestYAMLKeepsEveryFieldInOrderAndLineBreaksButNoEscapeSequence(t *testing.T) {
	e := Event{
		ID: "b81d07c4-0b4d-4c1a-9e2f-7a6b5c4d3e2f", TS: time.Date(2026, 12, 10, 9, 2, 0, 0, time.UTC), Type: Annotated,
		Actor: Actor{Kind: Human, User: "reuben"}, Event: "3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f",
		Comment: "red \x1b[31mtext\x1b[0m\nand a bell\a",
	}
	out, err := e.YAML(time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	want := `id: b81d07c4-0b4d-4c1a-9e2f-7a6b5c4d3e2f
ts: 2026-12-10T09:02:00Z
type: annotated
actor:
  kind: human
  user: reuben
event: 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f
verdict: null
comment: |-
  red text
  and a bell
`
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
}

func TestFeedbackNamesTheEventsAndTheLogTheAgentCanRead(t *testing.T) {
	e := Effort{Name: "svc", File: "2026-12-10-svc.jsonl"}
	got := Feedback(e, []string{"3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f", "b81d07c4-0b4d-4c1a-9e2f-7a6b5c4d3e2f"}, "wrong region:\nuse eu-west-1")
	want := "Feedback on effort svc, events 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f, b81d07c4-0b4d-4c1a-9e2f-7a6b5c4d3e2f of ~/efforts/2026-12-10-svc.jsonl: wrong region: use eu-west-1 " +
		"[When you act on it, log your decision with effort_log, with event 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f, event b81d07c4-0b4d-4c1a-9e2f-7a6b5c4d3e2f in evidence.]"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := Feedback(e, []string{"3f9c2a1e-0b4d"}, "no"); !strings.Contains(got, "event 3f9c2a1e-0b4d of") {
		t.Errorf("one event: %q", got)
	}
}
