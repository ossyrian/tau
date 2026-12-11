// Package effort keeps the logs of efforts. An effort is a concerted push to
// do one thing, across sessions and repos. Its log, one event per line in
// <date>-<name>.jsonl, is the single source of truth for it: agents append
// the decisions they make, the user appends annotations and comments, and
// nothing edits an event once it is written.
//
// The user, and only the user, chooses which session works on which effort:
// tau, or /effort in Pi, writes one file per session to a state directory.
// A subagent works on the effort of the session that spawned it when that
// session shares it.
package effort

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/agnivade/levenshtein"
	"github.com/charmbracelet/x/ansi"
	"github.com/ossyrian/tau/internal/name"
	"github.com/sahilm/fuzzy"
	"gopkg.in/yaml.v3"
)

const (
	dateLayout = "2006-01-02"
	logExt     = ".jsonl"
)

// Store is one profile's efforts.
type Store struct {
	// Dir holds the logs. The container mounts it read/write.
	Dir string
	// StateDir holds a file per session that works on an effort, named after
	// the session and holding the log's file name. The container mounts it
	// read-only.
	StateDir string
	Now      func() time.Time
	// User is the host user, the actor of the events the user writes.
	User string
}

// Effort is one log in the store.
type Effort struct {
	Name    string
	Created string // the date in the file name, YYYY-MM-DD
	File    string // the log's file name
	Path    string
	Events  int
	Last    time.Time // the time of the last event; zero when there is none
	// Sessions are the sessions working on the effort, in order.
	Sessions []string
}

// Log is an effort with its events. Bad lists the line numbers, from 1, of
// the lines that are not events.
type Log struct {
	Effort
	Events []Event
	Bad    []int
	// supersededBy maps the id of each decision that no longer holds to the
	// first decision that superseded it.
	supersededBy map[string]string
}

// SupersededBy is the id of the decision that superseded the event id
// names, if one did.
func (l Log) SupersededBy(id string) (string, bool) {
	by, ok := l.supersededBy[id]
	return by, ok
}

// Columns are the titles of Cells: Columns, and SUPERSEDED BY when a
// decision of the log supersedes another.
func (l Log) Columns() []string {
	if len(l.supersededBy) == 0 {
		return slices.Clone(Columns)
	}
	return append(slices.Clone(Columns), "SUPERSEDED BY")
}

// Cells are e's columns, as Columns names them. SUPERSEDED BY is the decision
// that replaced e, which no longer holds.
func (l Log) Cells(e Event, loc *time.Location) []string {
	if len(l.supersededBy) == 0 {
		return e.Cells(loc)
	}
	by, ok := l.SupersededBy(e.ID)
	if !ok {
		return append(e.Cells(loc), "")
	}
	return append(e.Cells(loc), Short(by))
}

// linkSupersessions fills supersededBy. Only a decision supersedes, and only
// an earlier decision of the log; the first to name one wins.
func (l *Log) linkSupersessions() {
	l.supersededBy = map[string]string{}
	decided := map[string]bool{}
	for _, e := range l.Events {
		if e.Type != Decided {
			continue
		}
		for _, id := range e.Supersedes {
			if _, done := l.supersededBy[id]; decided[id] && !done {
				l.supersededBy[id] = e.ID
			}
		}
		decided[e.ID] = true
	}
}

// Find returns the event that ref names: its id, or a prefix of at least
// MinRef characters that only its id starts with.
func (l Log) Find(ref string) (Event, error) {
	if len(ref) < MinRef {
		return Event{}, fmt.Errorf("event %q: give at least %d characters of its id", ref, MinRef)
	}
	var found []Event
	for _, e := range l.Events {
		if strings.HasPrefix(e.ID, ref) {
			found = append(found, e)
		}
	}
	switch len(found) {
	case 0:
		return Event{}, fmt.Errorf("no event %s in %s", ref, l.File)
	case 1:
		return found[0], nil
	}
	return Event{}, fmt.Errorf("%s names %d events of %s; give more of the id", ref, len(found), l.File)
}

// parseFile reads a log's file name: "2026-12-10-new-service.jsonl".
func parseFile(file string) (created, effort string, ok bool) {
	base, isLog := strings.CutSuffix(file, logExt)
	if !isLog || len(base) <= len(dateLayout)+1 || base[len(dateLayout)] != '-' {
		return "", "", false
	}
	created, effort = base[:len(dateLayout)], base[len(dateLayout)+1:]
	if _, err := time.Parse(dateLayout, created); err != nil || !name.Effort.MatchString(effort) {
		return "", "", false
	}
	return created, effort, true
}

// List returns every effort, the newest first.
func (s *Store) List() ([]Effort, error) {
	dirEntries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	assigned, err := s.assignments()
	if err != nil {
		return nil, err
	}
	var out []Effort
	for _, de := range dirEntries {
		created, n, ok := parseFile(de.Name())
		if !ok || !de.Type().IsRegular() {
			continue
		}
		e := Effort{Name: n, Created: created, File: de.Name(), Path: filepath.Join(s.Dir, de.Name()), Sessions: assigned[de.Name()]}
		log, err := read(e)
		if err != nil {
			return nil, err
		}
		e.Events = len(log.Events)
		if len(log.Events) > 0 {
			e.Last = log.Events[len(log.Events)-1].TS
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Effort) int { return strings.Compare(b.File, a.File) })
	return out, nil
}

// Get returns the named effort.
func (s *Store) Get(effort string) (Effort, error) {
	list, err := s.List()
	if err != nil {
		return Effort{}, err
	}
	if i := slices.IndexFunc(list, func(e Effort) bool { return e.Name == effort }); i >= 0 {
		return list[i], nil
	}
	return Effort{}, fmt.Errorf("no effort %q; tau efforts new %s creates it", effort, effort)
}

// New creates an empty log for an effort that started today.
func (s *Store) New(effort string) (Effort, error) {
	if !name.Effort.MatchString(effort) {
		return Effort{}, fmt.Errorf("invalid effort name %q: use lowercase letters and digits, words joined by single hyphens", effort)
	}
	if e, err := s.Get(effort); err == nil {
		return Effort{}, fmt.Errorf("effort %q exists: %s", effort, e.File)
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return Effort{}, err
	}
	created := s.Now().Format(dateLayout)
	file := created + "-" + effort + logExt
	path := filepath.Join(s.Dir, file)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return Effort{}, err
	}
	return Effort{Name: effort, Created: created, File: file, Path: path}, f.Close()
}

// assignment is a session's state file: the log of the effort it works on,
// and when tmux created the session. tmux keeps a session's creation time
// through a rename, and a new session of the same name has a new one, so the
// pair names one session for good.
type assignment struct {
	Log     string `json:"log"`
	Created int64  `json:"created"`
}

// assigned reads session's state file.
func (s *Store) assigned(session string) (assignment, bool, error) {
	data, err := os.ReadFile(filepath.Join(s.StateDir, session))
	if errors.Is(err, os.ErrNotExist) {
		return assignment{}, false, nil
	}
	if err != nil {
		return assignment{}, false, err
	}
	var a assignment
	if err := json.Unmarshal(data, &a); err != nil {
		return assignment{}, false, nil
	}
	return a, true, nil
}

// assignments maps each log's file name to the sessions assigned to it.
func (s *Store) assignments() (map[string][]string, error) {
	dirEntries, err := os.ReadDir(s.StateDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, de := range dirEntries {
		if !de.Type().IsRegular() || !name.File.MatchString(de.Name()) {
			continue
		}
		a, ok, err := s.assigned(de.Name())
		if err != nil {
			return nil, err
		}
		if ok && a.Log != "" {
			out[a.Log] = append(out[a.Log], de.Name())
		}
	}
	return out, nil
}

func checkSession(session string) error {
	if !name.File.MatchString(session) {
		return fmt.Errorf("invalid session name %q", session)
	}
	return nil
}

// decided reads the choice made for the session named session that tmux
// created at created: an effort, or none when the assignment's Log is "".
// It is false when no choice was made for that session.
func (s *Store) decided(session string, created time.Time) (assignment, bool, error) {
	if err := checkSession(session); err != nil {
		return assignment{}, false, err
	}
	a, ok, err := s.assigned(session)
	if err != nil || !ok || a.Created != created.Unix() {
		return assignment{}, false, err
	}
	return a, true, nil
}

// effortOf is the effort an assignment names. None, or a gone log, is none.
func (s *Store) effortOf(a assignment) (Effort, bool, error) {
	if a.Log == "" {
		return Effort{}, false, nil
	}
	list, err := s.List()
	if err != nil {
		return Effort{}, false, err
	}
	i := slices.IndexFunc(list, func(e Effort) bool { return e.File == a.Log })
	if i < 0 {
		return Effort{}, false, nil
	}
	return list[i], true, nil
}

// Of returns the effort the user chose for the session named session that
// tmux created at created.
func (s *Store) Of(session string, created time.Time) (Effort, bool, error) {
	a, ok, err := s.decided(session, created)
	if err != nil || !ok {
		return Effort{}, false, err
	}
	return s.effortOf(a)
}

// For returns the effort a session works on: the nearest choice the user made
// for it or for a session it was started from. chain is the session's
// TAU_EFFORT_FROM, those sessions nearest first, as name@created. A choice of
// no effort counts, so the subagents a deactivated session shared its effort
// with work on none. A
// malformed link, or one that names a gone session, holds no choice.
func (s *Store) For(session string, created time.Time, chain string) (Effort, bool, error) {
	if a, ok, err := s.decided(session, created); ok || err != nil {
		if err != nil {
			return Effort{}, false, err
		}
		return s.effortOf(a)
	}
	for link := range strings.SplitSeq(chain, ",") {
		n, at, ok := strings.Cut(link, "@")
		unix, err := strconv.ParseInt(at, 10, 64)
		if !ok || err != nil || checkSession(n) != nil {
			continue
		}
		if a, ok, err := s.decided(n, time.Unix(unix, 0)); ok || err != nil {
			if err != nil {
				return Effort{}, false, err
			}
			return s.effortOf(a)
		}
	}
	return Effort{}, false, nil
}

// Clear ends every assignment. Recreating the container ends every session.
func (s *Store) Clear() error {
	dirEntries, err := os.ReadDir(s.StateDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, de := range dirEntries {
		if de.Type().IsRegular() {
			errs = append(errs, os.Remove(filepath.Join(s.StateDir, de.Name())))
		}
	}
	return errors.Join(errs...)
}

// Activate makes the session named session that tmux created at created work
// on the named effort. It writes the session's state file by renaming a new
// file over it, so a reader in the container never sees half of it.
func (s *Store) Activate(effort, session string, created time.Time) (Effort, error) {
	if err := checkSession(session); err != nil {
		return Effort{}, err
	}
	e, err := s.Get(effort)
	if err != nil {
		return Effort{}, err
	}
	if err := s.write(session, assignment{Log: e.File, Created: created.Unix()}); err != nil {
		return Effort{}, err
	}
	e.Sessions = append(slices.DeleteFunc(e.Sessions, func(x string) bool { return x == session }), session)
	slices.Sort(e.Sessions)
	return e, nil
}

// write puts a in session's state file by renaming a new file over it, so a
// reader never sees half of it.
func (s *Store) write(session string, a assignment) error {
	if err := os.MkdirAll(s.StateDir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.StateDir, ".session-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), 0o644)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.StateDir, session)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Deactivate makes the session named session that tmux created at created
// work on no effort, even one it would take from the session it was started
// from. It reports the effort the session had chosen.
func (s *Store) Deactivate(session string, created time.Time) (Effort, bool, error) {
	was, ok, err := s.Of(session, created)
	if err != nil {
		return Effort{}, false, err
	}
	return was, ok, s.write(session, assignment{Created: created.Unix()})
}

// Forget removes session's state file, for a session that ended: a later
// session of the same name starts with no choice made.
func (s *Store) Forget(session string) error {
	if err := checkSession(session); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.StateDir, session)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Matches are the names of the efforts like query, the best first: those that
// hold its letters in order, then those a typo or two away.
func (s *Store) Matches(query string) ([]string, error) {
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(list))
	for i, e := range list {
		names[i] = e.Name
	}
	var out []string
	for _, m := range fuzzy.Find(query, names) {
		out = append(out, m.Str)
	}
	var typos []string
	for _, n := range names {
		if !slices.Contains(out, n) && levenshtein.ComputeDistance(query, n) <= max(1, len(query)/4) {
			typos = append(typos, n)
		}
	}
	slices.SortStableFunc(typos, func(a, b string) int {
		return levenshtein.ComputeDistance(query, a) - levenshtein.ComputeDistance(query, b)
	})
	return append(out, typos...), nil
}

// Read returns the named effort's log.
func (s *Store) Read(effort string) (Log, error) {
	e, err := s.Get(effort)
	if err != nil {
		return Log{}, err
	}
	return read(e)
}

func read(e Effort) (Log, error) {
	data, err := os.ReadFile(e.Path)
	if err != nil {
		return Log{}, err
	}
	log := Log{Effort: e}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var event Event
		if err := json.Unmarshal(line, &event); err != nil {
			log.Bad = append(log.Bad, n)
			continue
		}
		log.Events = append(log.Events, event)
	}
	log.linkSupersessions()
	return log, sc.Err()
}

// YAML is the effort as the list shows it, in full, as YAML.
func (e Effort) YAML(loc *time.Location) (string, error) {
	var last time.Time
	if !e.Last.IsZero() {
		last = e.Last.In(loc)
	}
	sessions := e.Sessions
	if sessions == nil {
		sessions = []string{}
	}
	return encodeYAML(struct {
		Name     string    `yaml:"name"`
		File     string    `yaml:"file"`
		Created  string    `yaml:"created"`
		Events   int       `yaml:"events"`
		Last     time.Time `yaml:"last_event,omitempty"`
		Sessions []string  `yaml:"sessions"`
	}{e.Name, e.File, e.Created, e.Events, last, sessions})
}

func encodeYAML(v any) (string, error) {
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	err := enc.Encode(v)
	return b.String(), errors.Join(err, enc.Close())
}

// cleanText is clean that keeps line breaks.
func cleanText(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = clean(l)
	}
	return strings.Join(lines, "\n")
}

// ContainerDir is where the container mounts a profile's logs, from the
// profile user's home.
const ContainerDir = "~/efforts"

// Feedback is the message that gives an agent the user's one-time note on
// some events of a log. It names the events by their full ids, and the log,
// rather than copying them: the log is the source of truth, and the agent
// greps it for the ids. It ends with how to log what the agent does about
// it, in brackets, apart from the user's note. It is one line, since tmux
// types it into the session and a line break would send it early.
func Feedback(e Effort, ids []string, note string) string {
	noun := "event"
	if len(ids) > 1 {
		noun = "events"
	}
	refs := make([]string, len(ids))
	for i, id := range ids {
		refs[i] = "event " + id
	}
	return fmt.Sprintf("Feedback on effort %s, %s %s of %s/%s: %s [When you act on it, log your decision with effort_log, with %s in evidence.]",
		e.Name, noun, strings.Join(ids, ", "), ContainerDir, e.File, clean(note), strings.Join(refs, ", "))
}

// clean keeps a cell to one line of printable text.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, ansi.Strip(s))
	return strings.Join(strings.Fields(s), " ")
}
