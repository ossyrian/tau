package tau

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ossyrian/tau/internal/effort"
	"github.com/ossyrian/tau/internal/session"
)

// SessionEfforts maps the SessionKey of each session that works on an effort,
// in every profile, to the effort's name.
func (t *Tau) SessionEfforts() (map[string]string, error) {
	all, err := t.All()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, p := range all {
		list, err := p.Efforts.List()
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			for _, s := range e.Sessions {
				out[SessionKey(session.Info{Profile: p.Name, Name: s})] = e.Name
			}
		}
	}
	return out, nil
}

// NewSession starts a session that works on effortName, or on no effort when
// effortName is "". A gone session of the same name may have worked on an
// effort; the new one never inherits it.
func (p *Profile) NewSession(name, effortName string) (string, error) {
	if effortName != "" {
		if _, err := p.Efforts.Get(effortName); err != nil {
			return "", err
		}
	}
	created, err := p.Sessions.Create(name)
	if err != nil {
		return "", err
	}
	if effortName == "" {
		_, _, err = p.Efforts.Deactivate(created)
	} else {
		_, err = p.Efforts.Activate(effortName, created)
	}
	return created, err
}

// KillSession ends a session and what it worked on, so a later session of the
// same name starts on no effort.
func (p *Profile) KillSession(name string) (string, error) {
	killed, err := p.Sessions.Kill(name)
	if err != nil {
		return "", err
	}
	_, _, err = p.Efforts.Deactivate(killed)
	return killed, err
}

// SendFeedback gives the agent in session the user's one-time note on some
// lines of an effort's log, to steer it. The note is not written to the log.
// An empty session starts a new one with the note as its first prompt. It
// returns the session's name.
func (p *Profile) SendFeedback(effortName string, lines []int, note, to string) (string, error) {
	log, err := p.Efforts.Read(effortName)
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", errors.New("pick at least one line of the log")
	}
	if strings.TrimSpace(note) == "" {
		return "", errors.New("the feedback is empty")
	}
	for _, n := range lines {
		if !slices.ContainsFunc(log.Entries, func(e effort.Entry) bool { return e.Line == n }) {
			return "", fmt.Errorf("line %d is not an entry of %s", n, log.File)
		}
	}
	msg := effort.Feedback(log.Effort, lines, note)
	if to == "" {
		return p.Sessions.CreateWith("", msg)
	}
	return to, p.Sessions.Send(to, session.Input{Text: msg}, session.Input{Key: "Enter"})
}
