package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestTheDetailWrapsAtSpacesAndAgainWhenTheWidthChanges(t *testing.T) {
	d := newDetail()
	d.SetSize(12, 10)
	d.Set("alpha beta gamma\tdelta")
	for w, want := range map[int][]string{
		12: {"alpha beta", "gamma", "delta"},
		30: {"alpha beta gamma    delta"},
	} {
		d.SetSize(w, 10)
		var got []string
		for l := range strings.Lines(ansi.Strip(d.View())) {
			if l = strings.TrimSpace(l); l != "" {
				got = append(got, l)
			}
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("width %d: lines %q, want %q", w, got, want)
		}
	}
}
