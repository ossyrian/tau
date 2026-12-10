// Package cmd implements the tau command line.
package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/ossyrian/tau/internal/build"
	"github.com/ossyrian/tau/internal/config"
	"github.com/ossyrian/tau/internal/container"
	"github.com/ossyrian/tau/internal/render"
	"github.com/ossyrian/tau/internal/tau"
	"github.com/ossyrian/tau/internal/theme"
	"github.com/ossyrian/tau/internal/tui"
	"github.com/spf13/cobra"
)

// App is the tau CLI. Every outside effect is a field, so tests run it
// against buffers, a fake docker and a temporary home.
type App struct {
	Stdout, Stderr io.Writer
	// LookupEnv reads an environment variable, as os.LookupEnv does.
	LookupEnv func(string) (string, bool)
	// Interactive is true when stdin and stdout are terminals.
	Interactive bool
	// Pretty is true when stdout is a terminal: output is coloured.
	Pretty bool
	// NoColor drops colour even on a terminal (the NO_COLOR convention).
	NoColor bool
	Docker  tau.Docker
	// TUI runs the interactive interface on a profile.
	TUI func(*tau.Profile) error
	// Resolve shows the drift-resolution screen for a config.
	Resolve func(*config.Config) error
	// ChooseEffort asks which effort a new session works on when the name
	// given matches none: one of matches, or a new effort.
	ChooseEffort func(query string, matches []string) (tui.EffortChoice, error)

	tau *tau.Tau
	p   *tau.Profile
}

func (a *App) env(key string) string {
	v, _ := a.LookupEnv(key)
	return v
}

// open wires the tau home and selects a profile: the --profile flag, else
// $TAU_PROFILE, else the default.
func (a *App) open(flag string) error {
	ports, set := a.LookupEnv("PI_PORTS")
	if !set {
		ports = "8400-8409"
	}
	home := a.env("HOME")
	a.tau = tau.Open(tau.Options{
		Home:          home,
		User:          cmp.Or(a.env("USER"), filepath.Base(home)),
		TauHome:       cmp.Or(a.env("TAU_HOME"), filepath.Join(home, ".tau")),
		Repo:          tau.RepoDir(a.env("TAU_REPO")),
		ContainerName: cmp.Or(a.env("TAU_CONTAINER"), "tau"),
		ImageTag:      a.imageTag(),
		Ports:         ports,
		PiCmd:         cmp.Or(a.env("PI_CMD"), "pi"),
		Docker:        a.Docker,
		Stderr:        a.Stderr,
	})
	p, err := a.tau.Profile(cmp.Or(flag, a.env("TAU_PROFILE")))
	a.p = p
	return err
}

func (a *App) imageTag() string { return cmp.Or(a.env("TAU_IMAGE"), "tau:latest") }

// NewRootCmd builds the tau command tree.
func (a *App) NewRootCmd() *cobra.Command {
	var interactive bool
	var profileName string
	root := &cobra.Command{
		Use:   "tau",
		Short: "a sandbox for the Pi coding agent",
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			return a.open(profileName)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !interactive {
				return cmd.Help()
			}
			if !a.Interactive {
				return errors.New("the interactive interface needs a terminal")
			}
			return a.TUI(a.p)
		},
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.Flags().BoolVarP(&interactive, "interactive", "i", false, "open the interactive interface")
	root.PersistentFlags().StringVarP(&profileName, "profile", "p", "", "act on the profile `NAME` (default: $TAU_PROFILE, else the default profile)")

	root.AddCommand(a.sessionCommands()...)
	root.AddCommand(
		a.statusCmd(),
		a.buildCmd(),
		a.lifecycleCmd("start", "start the container", (*tau.Tau).Start),
		a.lifecycleCmd("stop", "stop the container", (*tau.Tau).Stop),
		a.lifecycleCmd("restart", "restart the container", (*tau.Tau).Restart),
		a.skillsCmd(),
		a.packagesCmd(),
		a.workspacesCmd(),
		a.profilesCmd(),
		a.proxiesCmd(),
		a.effortsCmd(),
		parent("sessions", "manage sessions", a.sessionCommands()...),
		&cobra.Command{Use: "shell", Short: "open a shell in the container", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
			return a.p.Sessions.Shell()
		}},
		hidden(a.envCmd()),
	)
	return root
}

// parent makes a command that only holds subcommands: on its own it shows its
// help, and a word that is not a subcommand is an error.
func parent(use, short string, subs ...*cobra.Command) *cobra.Command {
	c := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(subs...)
	return c
}

func hidden(c *cobra.Command) *cobra.Command {
	c.Hidden = true
	return c
}

func (a *App) buildCmd() *cobra.Command {
	var (
		print, noCache, ignore bool
		repo, tag              string
	)
	c := &cobra.Command{Use: "build", Short: "build the container image", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		cfgs, err := a.settleAll(ignore)
		if err != nil {
			return err
		}
		b := &build.Builder{Repo: cmp.Or(repo, a.env("TAU_REPO"), "."), Tag: tag, D: a.Docker}
		plan, err := b.Plan(cfgs)
		if err != nil {
			return err
		}
		if print {
			fmt.Fprint(a.Stdout, plan.Dockerfile)
			return nil
		}
		return b.Build(plan, noCache, a.Stdout)
	}}
	f := c.Flags()
	f.BoolVar(&print, "print", false, "print the Dockerfile instead of building")
	f.BoolVar(&noCache, "no-cache", false, "do not use the Docker build cache")
	f.BoolVar(&ignore, "ignore-drift", false, "build from config.yaml and ignore config.runtime.yaml")
	f.StringVar(&repo, "repo", "", "use the Dockerfile in `DIR`")
	f.StringVar(&tag, "tag", a.imageTag(), "tag the image as `NAME`")
	return c
}

// settleAll loads every profile's config for a build. Unless ignore is set,
// it makes sure no profile has drift that needs a decision: in a terminal it
// shows the resolve screen, otherwise it fails.
func (a *App) settleAll(ignore bool) ([]build.ProfileConfig, error) {
	cfgs, err := a.tau.Configs()
	if err != nil || ignore {
		return cfgs, err
	}
	for i, c := range cfgs {
		if cfgs[i].Config, err = a.settle(c); err != nil {
			return nil, err
		}
	}
	return cfgs, nil
}

func (a *App) settle(c build.ProfileConfig) (*config.Config, error) {
	d := c.Config.Diff()
	if !d.NeedsResolution() {
		return c.Config, nil
	}
	where := ""
	if c.Profile.Name != "default" {
		where = " in profile " + c.Profile.Name
	}
	if !a.Interactive {
		return nil, fmt.Errorf("config.runtime.yaml differs from config.yaml%s (%s).\n"+
			"Run `tau packages resolve` in a terminal, or pass --ignore-drift to build from config.yaml only",
			where, strings.Join(d.Undecided(), ", "))
	}
	if err := a.Resolve(c.Config); err != nil {
		return nil, err
	}
	resolved, err := config.Load(c.Profile.Dir)
	if err != nil {
		return nil, err
	}
	if d := resolved.Diff(); d.NeedsResolution() {
		return nil, fmt.Errorf("unresolved differences remain%s (%s); nothing was built", where, strings.Join(d.Undecided(), ", "))
	}
	return resolved, nil
}

func (a *App) packagesCmd() *cobra.Command {
	var exit bool
	diff := &cobra.Command{Use: "diff", Short: "show how config.runtime.yaml differs from config.yaml", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		c, err := config.Load(a.p.Dir)
		if err != nil {
			return err
		}
		d := c.Diff()
		var rows [][]string
		for _, g := range []struct {
			kind  string
			names []string
		}{{"runtime-only", d.RuntimeOnly}, {"changed", d.Changed}, {"base-only", d.BaseOnly}} {
			for _, n := range g.names {
				rows = append(rows, []string{g.kind, n})
			}
		}
		a.profileTable([]render.Column{{Title: "CHANGE"}, {Title: "PACKAGE"}}, rows)
		if exit && d.NeedsResolution() {
			return errors.New("drift needs a decision")
		}
		return nil
	}}
	diff.Flags().BoolVar(&exit, "exit-code", false, "exit 1 when drift needs a decision")

	return parent("packages", "manage packages",
		&cobra.Command{Use: "list", Short: "list packages", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
			c, err := config.Load(a.p.Dir)
			if err != nil {
				return err
			}
			entries, err := c.Resolve()
			if err != nil {
				return err
			}
			rows := make([][]string, len(entries))
			for i, e := range entries {
				rows[i] = []string{e.Name, e.As, strings.Join(e.Needs, ", "), installMethod(e.Package)}
			}
			a.profileTable([]render.Column{{Title: "NAME"}, {Title: "AS"}, {Title: "NEEDS"}, {Title: "INSTALL"}}, rows)
			return nil
		}},
		diff,
		&cobra.Command{Use: "resolve", Short: "resolve differences between the config files", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
			c, err := config.Load(a.p.Dir)
			if err != nil {
				return err
			}
			if !c.Diff().NeedsResolution() {
				a.out().Note("no drift to resolve")
				return nil
			}
			if !a.Interactive {
				return errors.New("resolving needs a terminal")
			}
			return a.Resolve(c)
		}},
	)
}

// installMethod says how a package is installed: "apt: x, y" or "script".
func installMethod(p config.Package) string {
	if len(p.Apt) > 0 {
		return "apt: " + strings.Join(p.Apt, ", ")
	}
	return "script"
}

// nameFlag is --name for session new. A second --name is an error, not an
// override.
type nameFlag struct{ value string }

func (n *nameFlag) String() string { return n.value }
func (n *nameFlag) Type() string   { return "name" }
func (n *nameFlag) Set(v string) error {
	if n.value != "" {
		return errors.New("name given twice")
	}
	if v == "" {
		return errors.New("name is empty")
	}
	n.value = v
	return nil
}

// sessionCommands builds new, list, attach and kill. A cobra command has one
// parent, so each call makes a fresh set.
func (a *App) sessionCommands() []*cobra.Command {
	var name nameFlag
	var effortName string
	newCmd := &cobra.Command{Use: "new [NAME]", Short: "start a new session", Args: cobra.MaximumNArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		if len(args) == 1 && name.value != "" {
			return errors.New("give the name once, either as an argument or with --name")
		}
		n := name.value
		if len(args) == 1 {
			n = args[0]
		}
		workOn, err := a.effortFor(effortName)
		if err != nil {
			return err
		}
		n, err = a.p.NewSession(n, workOn)
		if err != nil {
			return err
		}
		a.out().Done("started session", n, "")
		if workOn != "" {
			a.note("%s works on the effort %s", n, workOn)
		}
		return a.p.Sessions.AttachNew(n)
	}}
	newCmd.Flags().Var(&name, "name", "name the session `NAME`")
	newCmd.Flags().StringVar(&effortName, "effort", "", "have the session work on the effort `NAME`")

	return []*cobra.Command{
		newCmd,
		{Use: "list", Short: "list sessions", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
			infos, _, err := a.tau.Snapshot(0)
			if err != nil {
				if _, why := a.tau.Sessions(); why != nil {
					return why
				}
				return err
			}
			efforts, err := a.tau.SessionEfforts(infos)
			if err != nil {
				return err
			}
			rows := make([][]string, len(infos))
			for i, s := range infos {
				rows[i] = []string{s.Profile, s.Name, s.Kind, cmp.Or(efforts[tau.SessionKey(s)], render.None), render.Ago(time.Now(), s.Created), render.Ago(time.Now(), s.Active)}
			}
			a.out().Table([]render.Column{
				{Title: "PROFILE"},
				{Title: "NAME", Style: func(string) lipgloss.Style { return theme.Info }},
				{Title: "TYPE"}, {Title: "EFFORT"}, {Title: "CREATED"}, {Title: "LAST ACTIVE"},
			}, rows)
			return nil
		}},
		{Use: "attach NAME", Short: "attach to a session", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
			return a.p.Sessions.Attach(args[0])
		}},
		{Use: "kill NAME", Short: "end a session", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
			n, err := a.p.KillSession(args[0])
			if err != nil {
				return err
			}
			a.out().Done("killed", n, "")
			return nil
		}},
	}
}

func (a *App) lifecycleCmd(name, short string, do func(*tau.Tau) (container.Outcome, error)) *cobra.Command {
	return &cobra.Command{Use: name, Short: short, Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		o, err := do(a.tau)
		if err != nil {
			return err
		}
		text, hint := o.Text()
		a.out().Outcome(string(o), text, hint)
		return nil
	}}
}
