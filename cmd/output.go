package cmd

import (
	"fmt"

	"github.com/ossyrian/tau/internal/render"
)

// out returns the renderer for stdout. Tables look the same everywhere; only
// colour depends on whether stdout is a terminal.
func (a *App) out() *render.Out {
	return &render.Out{W: a.Stdout, Pretty: a.Pretty, NoColor: a.NoColor}
}

// profileTable prints a table of the selected profile's data: PROFILE is the
// first column, and every row carries the profile's name.
func (a *App) profileTable(cols []render.Column, rows [][]string) {
	withProfile := make([][]string, len(rows))
	for i, r := range rows {
		withProfile[i] = append([]string{a.p.Name}, r...)
	}
	a.out().Table(append([]render.Column{{Title: "PROFILE"}}, cols...), withProfile)
}

// note prints a message for the person at the terminal. Scripts and the shell
// wrappers read stdout only, so messages go to stderr.
func (a *App) note(format string, args ...any) {
	fmt.Fprintf(a.Stderr, "tau: "+format+"\n", args...)
}
