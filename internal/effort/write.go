package effort

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"time"
)

// Annotate appends the user's verdict on the event of the named effort that
// ref names, with a comment that may be empty.
func (s *Store) Annotate(effortName, ref, verdict, comment string) (Event, error) {
	log, err := s.Read(effortName)
	if err != nil {
		return Event{}, err
	}
	target, err := log.Find(ref)
	if err != nil {
		return Event{}, err
	}
	return s.append(log.Effort, Event{Type: Annotated, Event: target.ID, Verdict: verdict, Comment: comment})
}

// Comment appends the user's comment on the named effort as a whole.
func (s *Store) Comment(effortName, comment string) (Event, error) {
	e, err := s.Get(effortName)
	if err != nil {
		return Event{}, err
	}
	return s.append(e, Event{Type: Commented, Comment: comment})
}

// append stamps event as the user's and appends it to e's log in one write,
// so a line never holds half of two events.
func (s *Store) append(e Effort, event Event) (Event, error) {
	event.ID, event.TS, event.Actor = newID(), s.Now().UTC(), Actor{Kind: Human, User: s.User}
	line, err := json.Marshal(event)
	if err != nil {
		return Event{}, err
	}
	f, err := os.OpenFile(e.Path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return Event{}, err
	}
	_, werr := f.Write(append(line, '\n'))
	return event, errors.Join(werr, f.Close())
}

// legacy is a line of a log from before events had types: a decision, or a
// start line that a run wrote when it picked up the log.
type legacy struct {
	TS        string `json:"ts"`
	Session   string `json:"session"`
	SessionID string `json:"session_id"`
	Phase     string `json:"phase"`
	Decision  string `json:"decision"`
	Evidence  string `json:"evidence"`
	Result    string `json:"result"`
}

var legacyLineRef = regexp.MustCompile(`\bline (\d+)\b`)

// Migrated is what Migrate did to a log.
type Migrated struct {
	// Decisions is how many lines became decided events.
	Decisions int
	// Starts is how many start lines were dropped: every event names the
	// session that wrote it, so they hold nothing more.
	Starts int
	// Backup is the log as it was.
	Backup string
}

// Migrate rewrites the named effort's log from the lines of the time before
// events had types: each decision becomes a decided event with a new id, and
// "line N" in its evidence becomes the event that line became. Lines that are
// events already stay as they are. It refuses a log with a line that is
// neither, and keeps the old log next to the new one. It is the one time a
// log is rewritten.
func (s *Store) Migrate(effortName string) (Migrated, error) {
	e, err := s.Get(effortName)
	if err != nil {
		return Migrated{}, err
	}
	data, err := os.ReadFile(e.Path)
	if err != nil {
		return Migrated{}, err
	}
	var out bytes.Buffer
	var m Migrated
	ids := map[int]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var event Event
		if json.Unmarshal(line, &event) == nil {
			out.Write(append(line, '\n'))
			continue
		}
		var old legacy
		if err := json.Unmarshal(line, &old); err != nil || old.Decision == "" {
			return Migrated{}, fmt.Errorf("line %d of %s is neither an event nor a decision", n, e.File)
		}
		if old.Phase == "start" {
			m.Starts++
			continue
		}
		event, err := fromLegacy(old, ids)
		if err != nil {
			return Migrated{}, fmt.Errorf("line %d of %s: %w", n, e.File, err)
		}
		ids[n] = event.ID
		encoded, err := json.Marshal(event)
		if err != nil {
			return Migrated{}, fmt.Errorf("line %d of %s: %w", n, e.File, err)
		}
		out.Write(append(encoded, '\n'))
		m.Decisions++
	}
	if err := sc.Err(); err != nil {
		return Migrated{}, err
	}
	if m.Decisions == 0 && m.Starts == 0 {
		return m, nil
	}
	m.Backup = e.Path + ".pre-migrate"
	if err := os.WriteFile(m.Backup, data, 0o644); err != nil {
		return Migrated{}, err
	}
	tmp := e.Path + ".migrating"
	if err := os.WriteFile(tmp, out.Bytes(), 0o644); err != nil {
		return Migrated{}, err
	}
	if err := unchanged(e, len(data)); err != nil {
		os.Remove(tmp)
		return Migrated{}, err
	}
	return m, os.Rename(tmp, e.Path)
}

// unchanged refuses a log that an agent appended to after Migrate read its
// size bytes: renaming over it would lose the event.
func unchanged(e Effort, size int) error {
	st, err := os.Stat(e.Path)
	if err != nil {
		return err
	}
	if st.Size() != int64(size) {
		return fmt.Errorf("%s grew while it was migrated; run it again", e.File)
	}
	return nil
}

func fromLegacy(old legacy, ids map[int]string) (Event, error) {
	ts, err := time.Parse(time.RFC3339Nano, old.TS)
	if err != nil {
		return Event{}, fmt.Errorf("ts %q: %w", old.TS, err)
	}
	evidence := legacyLineRef.ReplaceAllStringFunc(old.Evidence, func(ref string) string {
		n, _ := strconv.Atoi(legacyLineRef.FindStringSubmatch(ref)[1])
		if id, ok := ids[n]; ok {
			return "event " + Short(id)
		}
		return ref
	})
	return Event{
		ID: newID(), TS: ts, Type: Decided,
		Actor: Actor{Kind: Agent, Session: cmp.Or(old.Session, "unknown"), SessionID: cmp.Or(old.SessionID, "unknown")},
		Phase: old.Phase, Decision: old.Decision, Evidence: evidence, Result: old.Result,
	}, nil
}
