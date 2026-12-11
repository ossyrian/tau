package tui

import (
	"hash/fnv"
	"slices"
	"strings"
	"time"

	"github.com/ossyrian/tau/internal/session"
	"github.com/ossyrian/tau/internal/tau"
)

// activity is what a session's agent is doing, as its screen shows it.
type activity int

const (
	// idle: the screen has not changed since tau first saw it.
	idle activity = iota
	// working: the screen changed within the last settle period. Pi animates
	// while it works, so a working agent keeps changing its screen.
	working
	// waiting: the agent worked, then stopped. It has finished or wants an
	// answer, and nobody has looked yet.
	waiting
)

// settle is how long a screen must stay still after it changed before the
// session counts as waiting.
var settle = 3 * time.Second

type watch struct {
	hash    uint64
	changed time.Time // the last time the screen changed; zero if never seen to
	state   activity
}

// supervisor turns screen snapshots into what each session is doing. The
// interface owns one and shares it with the sections that show sessions; it
// is only touched on the interface's thread.
type supervisor struct {
	watches map[string]*watch
}

func newSupervisor() *supervisor { return &supervisor{watches: map[string]*watch{}} }

func screenHash(lines []string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(strings.Join(lines, "\n")))
	return h.Sum64()
}

// observe records a snapshot of every session's screen, keyed by
// tau.SessionKey, and returns the sessions that have just started waiting.
// A session missing from screens has ended and is forgotten.
func (s *supervisor) observe(now time.Time, screens map[string][]string) (started []string) {
	for key := range s.watches {
		if _, ok := screens[key]; !ok {
			delete(s.watches, key)
		}
	}
	for key, lines := range screens {
		h := screenHash(lines)
		w, seen := s.watches[key]
		switch {
		case !seen:
			s.watches[key] = &watch{hash: h}
		case h != w.hash:
			w.hash, w.changed, w.state = h, now, working
		case w.state == working && now.Sub(w.changed) >= settle:
			w.state = waiting
			started = append(started, key)
		}
	}
	slices.Sort(started)
	return started
}

// userFacing keeps the screens of the sessions that answer to the user. A
// subagent answers to the session that started it, whose bus wakes it when
// the subagent finishes, so a stopped subagent never waits for the user.
func userFacing(infos []session.Info, screens map[string][]string) map[string][]string {
	out := map[string][]string{}
	for _, i := range infos {
		key := tau.SessionKey(i)
		if lines, ok := screens[key]; ok && i.Kind != "subagent" {
			out[key] = lines
		}
	}
	return out
}

// state is what the session is doing.
func (s *supervisor) state(key string) activity {
	if w, ok := s.watches[key]; ok {
		return w.state
	}
	return idle
}

// since is when the session's screen last changed, or zero.
func (s *supervisor) since(key string) time.Time {
	if w, ok := s.watches[key]; ok {
		return w.changed
	}
	return time.Time{}
}

// acknowledge marks a waiting session as seen: the user looked at it.
func (s *supervisor) acknowledge(key string) {
	if w, ok := s.watches[key]; ok && w.state == waiting {
		w.state = idle
	}
}

// waiting lists the sessions waiting for the user, in order.
func (s *supervisor) waiting() []string {
	var out []string
	for key, w := range s.watches {
		if w.state == waiting {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}
