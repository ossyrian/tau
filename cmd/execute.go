package cmd

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/dockercli"
	"github.com/ossyrian/tau/internal/tau"
	"github.com/ossyrian/tau/internal/tui"
	"golang.org/x/term"
)

// Execute runs tau against the real process: its terminal, environment and
// Docker. Cobra prints errors and usage; a failed command exits 1.
func Execute() {
	app := &App{
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		LookupEnv:   os.LookupEnv,
		Interactive: term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())),
		Pretty:      term.IsTerminal(int(os.Stdout.Fd())),
		NoColor:     os.Getenv("NO_COLOR") != "",
		Docker:      dockercli.CLI{},
		TUI: func(p *tau.Profile) error {
			_, err := tea.NewProgram(tui.NewRoot(p), tea.WithFilter(tui.NewFilter().Filter)).Run()
			return err
		},
		Resolve: func(c *config.Config) error {
			final, err := tea.NewProgram(tui.NewResolve(c)).Run()
			if err == nil {
				fmt.Println(final.(tui.Resolve).Summary())
			}
			return err
		},
	}
	if err := app.NewRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}
