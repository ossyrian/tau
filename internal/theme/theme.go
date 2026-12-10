// Package theme holds the styles shared by the interactive interface and the
// command line. They use only the terminal's own 16 ANSI colours and text
// attributes, so the user's theme (and a transparent background) shows
// through. Nothing here sets a background colour or reverse video.
package theme

import "charm.land/lipgloss/v2"

// Each colour has one job. Magenta is where the user is: focus, selection,
// the brand. Blue is structure: rules, column headers, keys. Green is a
// good state, yellow one that needs a look, red a failure, cyan a name.
var (
	Title     = lipgloss.NewStyle().Bold(true)
	Dim       = lipgloss.NewStyle().Faint(true)
	Accent    = lipgloss.NewStyle().Foreground(lipgloss.Color("5")) // magenta
	Secondary = lipgloss.NewStyle().Foreground(lipgloss.Color("4")) // blue
	OK        = lipgloss.NewStyle().Foreground(lipgloss.Color("2")) // green
	Warn      = lipgloss.NewStyle().Foreground(lipgloss.Color("3")) // yellow
	Err       = lipgloss.NewStyle().Foreground(lipgloss.Color("1")) // red
	Info      = lipgloss.NewStyle().Foreground(lipgloss.Color("6")) // cyan

	Selected = Accent.Bold(true)
	Border   = lipgloss.NewStyle().Faint(true)
	Key      = lipgloss.NewStyle().Bold(true)
)
