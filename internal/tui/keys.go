package tui

import (
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/session"
)

// tmuxNames are tmux's names for the keys that have no character.
var tmuxNames = map[rune]string{
	tea.KeyEnter:     "Enter",
	tea.KeyBackspace: "BSpace",
	tea.KeyTab:       "Tab",
	tea.KeyEscape:    "Escape",
	tea.KeySpace:     "Space",
	tea.KeyUp:        "Up",
	tea.KeyDown:      "Down",
	tea.KeyLeft:      "Left",
	tea.KeyRight:     "Right",
	tea.KeyHome:      "Home",
	tea.KeyEnd:       "End",
	tea.KeyPgUp:      "PPage",
	tea.KeyPgDown:    "NPage",
	tea.KeyDelete:    "DC",
	tea.KeyInsert:    "IC",
}

// sessionInput is what a key press types into a session. It is false for a
// key tmux has no name for.
func sessionInput(k tea.Key) (session.Input, bool) {
	if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
		return session.Input{Text: k.Text}, true
	}
	name, named := tmuxNames[k.Code]
	if !named {
		if !unicode.IsPrint(k.Code) {
			return session.Input{}, false
		}
		name = string(k.Code)
	}
	prefix := ""
	if k.Mod&tea.ModCtrl != 0 {
		prefix += "C-"
	}
	if k.Mod&tea.ModAlt != 0 {
		prefix += "M-"
	}
	if named && k.Mod&tea.ModShift != 0 {
		prefix += "S-"
	}
	return session.Input{Key: prefix + name}, true
}
