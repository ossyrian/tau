package tau

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ossyrian/tau/internal/effort"
	"github.com/ossyrian/tau/internal/session"
)

// SessionEfforts maps the SessionKey of each of infos that works on an
// effort to the effort's name: the one the user assigned to it, else the one
// it takes from the session it was started from. infos come from Snapshot,
// which reads each session's chain.
func (t *Tau) SessionEfforts(infos []session.Info) (map[string]string, error) {
	out := map[string]string{}
	for _, in := range infos {
		p, err := t.Profile(in.Profile)
		if err != nil {
			return nil, err
		}
		e, ok, err := p.Efforts.For(in.Name, in.Created, in.EffortFrom)
		if err != nil {
			return nil, err
		}
		if ok {
			out[SessionKey(in)] = e.Name
		}
	}
	return out, nil
}

// clearEfforts ends every profile's assignments, when the container goes and
// takes every session with it.
func (t *Tau) clearEfforts() error {
	all, err := t.All()
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range all {
		errs = append(errs, p.Efforts.Clear())
	}
	return errors.Join(errs...)
}

// ActivateEffort makes the running session named session work on the named
// effort. The assignment holds for that session only: a session renamed to
// its name, or started later under it, does not get it.
func (p *Profile) ActivateEffort(effortName, sessionName string) (effort.Effort, error) {
	created, err := p.created(sessionName)
	if err != nil {
		return effort.Effort{}, err
	}
	return p.Efforts.Activate(effortName, sessionName, created)
}

// DeactivateEffort makes the running session named session work on no
// effort, not even its spawner's. It reports the effort it had.
func (p *Profile) DeactivateEffort(sessionName string) (effort.Effort, bool, error) {
	created, err := p.created(sessionName)
	if err != nil {
		return effort.Effort{}, false, err
	}
	return p.Efforts.Deactivate(sessionName, created)
}

// created is when tmux created the running session named sessionName.
func (p *Profile) created(sessionName string) (time.Time, error) {
	infos, err := p.Sessions.Sessions()
	if err != nil {
		return time.Time{}, err
	}
	i := slices.IndexFunc(infos, func(in session.Info) bool { return in.Name == sessionName })
	if i < 0 {
		return time.Time{}, fmt.Errorf("no session %q in profile %s", sessionName, p.Name)
	}
	return infos[i].Created, nil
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
		return created, p.Efforts.Forget(created)
	}
	_, err = p.ActivateEffort(effortName, created)
	return created, err
}

// KillSession ends a session and what it worked on, so a later session of the
// same name starts on no effort.
func (p *Profile) KillSession(name string) (string, error) {
	killed, err := p.Sessions.Kill(name)
	if err != nil {
		return "", err
	}
	return killed, p.Efforts.Forget(killed)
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
