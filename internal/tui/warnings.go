package tui

import (
	"bytes"
	"strings"
	"sync"
)

// warnings holds what tau writes to stderr while the interface runs, such as
// skipped skills and env_from output. The root shows it on the bottom line.
type warnings struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write keeps p until the root takes it. It is safe from any goroutine.
func (w *warnings) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// take returns the lines written so far, without tau's "tau: " prefix, and
// forgets them.
func (w *warnings) take() []string {
	w.mu.Lock()
	text := w.buf.String()
	w.buf.Reset()
	w.mu.Unlock()
	var lines []string
	for l := range strings.Lines(text) {
		if l = strings.TrimSpace(strings.TrimPrefix(l, "tau: ")); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}
