package tui

import (
	"strings"
	"testing"
)

// TestEveryPromptIsADialogOverTheSection opens each prompt the interface
// has. Each must draw as a dialog: a box in the middle of the screen whose
// title has a ╱ rule and whose last line names the keys that answer it, as
// the help line does, with the section drawn unmoved around it.
func TestEveryPromptIsADialogOverTheSection(t *testing.T) {
	const choose = "enter choose · j/k move · esc cancel"
	cases := []struct {
		section string
		effort  bool
		keys    []string
		title   string
		answer  string
	}{
		{"sessions", false, []string{"n"}, "new session", "enter create · esc cancel"},
		{"efforts", false, []string{"n"}, "new effort", "enter create · esc cancel"},
		{"efforts", true, []string{"a"}, "activate svc for", choose},
		{"efforts", true, []string{"tab", "a"}, "annotate event 11111111", choose},
		{"efforts", true, []string{"tab", "a", "j", "enter"}, "bad on event 11111111", "enter save · esc cancel"},
		{"efforts", true, []string{"tab", "c"}, "comment on svc", "enter save · esc cancel"},
		{"efforts", true, []string{"tab", "f"}, "feedback on svc, event 11111111", "enter next · esc cancel"},
		{"efforts", true, []string{"tab", "f", "x", "enter"}, "send the feedback to", choose},
		{"skills", false, []string{"p", "a"}, "add a skill path", "enter save · esc cancel"},
		{"workspaces", false, []string{"a"}, "directory to add", "enter next · esc cancel"},
		{"env", false, []string{"n"}, "new variable", "enter next · esc cancel"},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			f := newFixture(t)
			f.addSession("", "main")
			if c.effort {
				f.addEffort()
			}
			m := newRoot(t, f)
			open(t, m, c.section)
			last := len(c.keys) - 1
			send(t, m, c.keys[:last]...)
			before := strings.Split(screen(m), "\n")
			send(t, m, c.keys[last])
			out := screen(m)
			lines := strings.Split(out, "\n")
			at := -1
			for i, l := range lines {
				if strings.Contains(l, c.title) && strings.Contains(l, "╱") {
					at = i
				}
			}
			if at < 0 {
				t.Fatalf("no dialog titled %q:\n%s", c.title, out)
			}
			if at < len(lines)/5 || at > len(lines)*3/5 {
				t.Errorf("the dialog's title is on line %d of %d, not in the middle:\n%s", at, len(lines), out)
			}
			if !strings.Contains(out, c.answer) {
				t.Errorf("the dialog does not say %q:\n%s", c.answer, out)
			}
			if lines[1] != before[1] {
				t.Errorf("the section moved under the dialog:\nbefore %q\nafter  %q", before[1], lines[1])
			}
			if help := lines[len(lines)-1]; !strings.Contains(help, c.answer) {
				t.Errorf("the help line says %q, not what the dialog says, %q", help, c.answer)
			}
		})
	}
}

// TestTheConfirmationIsTheSameDialog checks that the question before a loss
// is drawn like every other dialog.
func TestTheConfirmationIsTheSameDialog(t *testing.T) {
	f := newFixture(t)
	f.addSession("", "main")
	m := newRoot(t, f)
	open(t, m, "sessions")
	send(t, m, "d")
	out := screen(m)
	for _, want := range []string{"Confirm ╱", "y yes · any other key cancels"} {
		if !strings.Contains(out, want) {
			t.Errorf("the confirmation lacks %q:\n%s", want, out)
		}
	}
}

// TestAClickBehindADialogDoesNothing checks that a dialog keeps the mouse
// from the list under it. The click is on the second session's row.
func TestAClickBehindADialogDoesNothing(t *testing.T) {
	f := newFixture(t)
	f.addSession("", "main")
	f.addSession("", "other")
	behind := click(40, 3)
	control := newRoot(t, f)
	open(t, control, "sessions")
	before := screen(control)
	drive(t, control, behind)
	if screen(control) == before {
		t.Fatal("with no dialog open the click changes nothing, so this test proves nothing")
	}
	m := newRoot(t, f)
	open(t, m, "sessions")
	send(t, m, "n")
	before = screen(m)
	drive(t, m, behind)
	if after := screen(m); after != before {
		t.Errorf("a click behind the dialog changed the screen:\n%s", after)
	}
}
