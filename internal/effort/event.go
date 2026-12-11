package effort

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The types of event. TAXONOMY in pi-config/agent/extensions/efforts/core.ts
// defines them and their fields. A test checks that this file matches it.
const (
	Decided   = "decided"
	Annotated = "annotated"
	Commented = "commented"
)

// The kinds of actor.
const (
	Agent = "agent"
	Human = "human"
)

// The verdicts of an annotation. Neutral is null in JSON.
const (
	Good    = "good"
	Bad     = "bad"
	Neutral = ""
)

type eventSpec struct {
	Actor  string   `json:"actor"`
	Fields []string `json:"fields"`
}

var (
	envelope    = []string{"id", "ts", "type", "actor"}
	actorFields = map[string][]string{Agent: {"kind", "session", "session_id"}, Human: {"kind", "user"}}
	eventSpecs  = map[string]eventSpec{
		Decided:   {Agent, []string{"phase", "decision", "rejected", "reason", "evidence", "result", "supersedes"}},
		Annotated: {Human, []string{"event", "verdict", "comment"}},
		Commented: {Human, []string{"comment"}},
	}
	verdicts = []string{Good, Bad, Neutral}
)

// Event is one line of a log. Every event holds every field of its type.
type Event struct {
	ID    string
	TS    time.Time
	Type  string
	Actor Actor
	// Phase, Decision, Rejected, Reason, Evidence, Result and Supersedes
	// belong to a decided event. Rejected is the option the decision did not
	// take, and Reason is why. A decision from before they existed has
	// neither.
	Phase, Decision, Rejected, Reason, Evidence, Result string
	// Supersedes are the ids of the decisions a decided event replaces. They
	// no longer hold.
	Supersedes []string
	// Event is the id of the event an annotation is about.
	Event string
	// Verdict is an annotation's Good, Bad or Neutral.
	Verdict string
	// Comment belongs to an annotation, where it may be empty, or to a
	// comment on the effort.
	Comment string
}

// Actor is who wrote an event. An agent is a tmux session and a Pi session
// id. A tmux session name can be used again, and a Pi session id cannot. A
// human is the host user.
type Actor struct {
	Kind, Session, SessionID, User string
}

// Name is the session of an agent or the user of a human.
func (a Actor) Name() string {
	if a.Kind == Agent {
		return a.Session
	}
	return a.User
}

// Short is the first 8 characters of an event's id, which tau shows.
func Short(id string) string { return id[:min(len(id), 8)] }

// MinRef is the shortest prefix of an id that names an event.
const MinRef = 4

// newID is a random UUID, version 4.
func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type field struct {
	key   string
	value any
}

func (a Actor) fields() []field {
	if a.Kind == Agent {
		return []field{{"kind", a.Kind}, {"session", a.Session}, {"session_id", a.SessionID}}
	}
	return []field{{"kind", a.Kind}, {"user", a.User}}
}

// fields are the event's fields in the order of the taxonomy. A neutral
// verdict is nil.
func (e Event) fields() []field {
	out := []field{{"id", e.ID}, {"ts", e.TS}, {"type", e.Type}, {"actor", e.Actor.fields()}}
	switch e.Type {
	case Decided:
		supersedes := e.Supersedes
		if supersedes == nil {
			supersedes = []string{}
		}
		return append(out, field{"phase", e.Phase}, field{"decision", e.Decision}, field{"rejected", e.Rejected}, field{"reason", e.Reason},
			field{"evidence", e.Evidence}, field{"result", e.Result}, field{"supersedes", supersedes})
	case Annotated:
		var verdict any
		if e.Verdict != Neutral {
			verdict = e.Verdict
		}
		return append(out, field{"event", e.Event}, field{"verdict", verdict}, field{"comment", e.Comment})
	default:
		return append(out, field{"comment", e.Comment})
	}
}

// MarshalJSON writes the event's fields in the order of the taxonomy.
func (e Event) MarshalJSON() ([]byte, error) {
	if err := e.check(); err != nil {
		return nil, err
	}
	return marshalFields(e.fields())
}

func marshalFields(fs []field) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fs {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(f.key)
		b.Write(key)
		b.WriteByte(':')
		var value []byte
		var err error
		if nested, ok := f.value.([]field); ok {
			value, err = marshalFields(nested)
		} else {
			value, err = json.Marshal(f.value)
		}
		if err != nil {
			return nil, err
		}
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// check reports why e is not fully formed.
func (e Event) check() error {
	spec, ok := eventSpecs[e.Type]
	if !ok {
		return fmt.Errorf("no event type %q", e.Type)
	}
	if e.ID == "" || e.TS.IsZero() {
		return errors.New("an event needs an id and a time")
	}
	if e.Actor.Kind != spec.Actor {
		return fmt.Errorf("a %s event is written by a %s, not a %q", e.Type, spec.Actor, e.Actor.Kind)
	}
	for _, f := range e.Actor.fields() {
		if f.value == "" {
			return fmt.Errorf("the actor's %s is empty", f.key)
		}
	}
	switch e.Type {
	case Decided:
		if e.Phase == "" || e.Decision == "" || e.Evidence == "" || e.Result == "" {
			return errors.New("a decided event needs a phase, a decision, evidence and a result")
		}
		for i, id := range e.Supersedes {
			if id == "" || id == e.ID || slices.Contains(e.Supersedes[:i], id) {
				return fmt.Errorf("supersedes %q: an id of another event, once", id)
			}
		}
	case Annotated:
		if e.Event == "" {
			return errors.New("an annotation needs the event it is about")
		}
		if !slices.Contains(verdicts, e.Verdict) {
			return fmt.Errorf("verdict %q is not good, bad or neutral", e.Verdict)
		}
		if e.Verdict == Neutral && strings.TrimSpace(e.Comment) == "" {
			return errors.New("a neutral annotation needs a comment")
		}
	case Commented:
		if strings.TrimSpace(e.Comment) == "" {
			return errors.New("the comment is empty")
		}
	}
	return nil
}

// decidedFieldsAddedLater are the fields a decided event gained after its
// first version, with the value an older event reads as: it supersedes
// nothing and names no rejected option or reason.
var decidedFieldsAddedLater = map[string]string{"supersedes": "[]", "rejected": `""`, "reason": `""`}

// UnmarshalJSON reads an event that holds exactly the fields of its type.
func (e *Event) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var out Event
	if err := json.Unmarshal(raw["type"], &out.Type); err != nil {
		return fmt.Errorf("type: %w", err)
	}
	spec, ok := eventSpecs[out.Type]
	if !ok {
		return fmt.Errorf("no event type %q", out.Type)
	}
	if out.Type == Decided {
		for key, missing := range decidedFieldsAddedLater {
			if _, ok := raw[key]; !ok {
				raw[key] = json.RawMessage(missing)
			}
		}
	}
	if err := exactKeys(raw, append(slices.Clone(envelope), spec.Fields...)); err != nil {
		return err
	}
	var actor map[string]json.RawMessage
	if err := json.Unmarshal(raw["actor"], &actor); err != nil {
		return fmt.Errorf("actor: %w", err)
	}
	if err := exactKeys(actor, actorFields[spec.Actor]); err != nil {
		return fmt.Errorf("actor: %w", err)
	}
	strs := map[*string]json.RawMessage{
		&out.ID: raw["id"], &out.Actor.Kind: actor["kind"], &out.Actor.Session: actor["session"],
		&out.Actor.SessionID: actor["session_id"], &out.Actor.User: actor["user"],
		&out.Phase: raw["phase"], &out.Decision: raw["decision"], &out.Rejected: raw["rejected"], &out.Reason: raw["reason"], &out.Evidence: raw["evidence"],
		&out.Result: raw["result"], &out.Event: raw["event"], &out.Comment: raw["comment"],
	}
	for dst, msg := range strs {
		if msg == nil {
			continue
		}
		if err := json.Unmarshal(msg, dst); err != nil {
			return err
		}
	}
	if out.Type == Decided {
		if string(raw["supersedes"]) == "null" {
			return errors.New("supersedes is null, not a list")
		}
		if err := json.Unmarshal(raw["supersedes"], &out.Supersedes); err != nil {
			return fmt.Errorf("supersedes: %w", err)
		}
	}
	if err := json.Unmarshal(raw["ts"], &out.TS); err != nil {
		return fmt.Errorf("ts: %w", err)
	}
	if out.Type == Annotated {
		var verdict *string
		if err := json.Unmarshal(raw["verdict"], &verdict); err != nil || (verdict != nil && *verdict == Neutral) {
			return fmt.Errorf("verdict %s is not good, bad or null", raw["verdict"])
		}
		if verdict != nil {
			out.Verdict = *verdict
		}
	}
	if err := out.check(); err != nil {
		return err
	}
	*e = out
	return nil
}

func exactKeys(raw map[string]json.RawMessage, want []string) error {
	for _, k := range want {
		if _, ok := raw[k]; !ok {
			return fmt.Errorf("no %s", k)
		}
	}
	for k := range raw {
		if !slices.Contains(want, k) {
			return fmt.Errorf("%s is not a field of the event", k)
		}
	}
	return nil
}

// Columns are the titles of Event.Cells, in order. Log.Columns adds
// SUPERSEDED BY to a log that holds a supersession.
var Columns = []string{"ID", "TIME", "BY", "TYPE", "PHASE", "WHAT", "EVIDENCE", "RESULT"}

// Cells are an event's columns up to RESULT, with escape sequences, control
// characters and line breaks removed. The time is in loc. A decision's
// rejected option and reason show only in full, in YAML. An annotation's WHAT is its
// verdict and comment, and its EVIDENCE is the event it is about.
// Log.Cells adds SUPERSEDED BY, which needs the rest of the log.
func (e Event) Cells(loc *time.Location) []string {
	cells := []string{Short(e.ID), e.TS.In(loc).Format("01-02 15:04"), clean(e.Actor.Name()), e.Type}
	switch e.Type {
	case Decided:
		return append(cells, clean(e.Phase), clean(e.Decision), clean(e.Evidence), clean(e.Result))
	case Annotated:
		what := VerdictText(e.Verdict)
		if c := clean(e.Comment); c != "" {
			what += ": " + c
		}
		return append(cells, "", what, "event "+Short(e.Event), "")
	default:
		return append(cells, "", clean(e.Comment), "", "")
	}
}

// VerdictText names a verdict: good, bad or neutral.
func VerdictText(v string) string { return cmp.Or(v, "neutral") }

// YAML is the event in full as YAML, its fields in the order of the taxonomy.
// Escape sequences and control characters are removed; line breaks stay. The
// time is in loc.
func (e Event) YAML(loc *time.Location) (string, error) {
	fs := e.fields()
	fs[1].value = e.TS.In(loc)
	node, err := yamlNode(fs)
	if err != nil {
		return "", err
	}
	return encodeYAML(node)
}

func yamlNode(fs []field) (*yaml.Node, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, f := range fs {
		value := &yaml.Node{}
		var err error
		switch v := f.value.(type) {
		case []field:
			value, err = yamlNode(v)
		case string:
			err = value.Encode(cleanText(v))
		default:
			err = value.Encode(v)
		}
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: f.key}, value)
	}
	return node, nil
}
