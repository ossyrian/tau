package cmd

import (
	"fmt"

	"github.com/ossyrian/tau/internal/render"
	"github.com/ossyrian/tau/internal/workspace"
	"github.com/spf13/cobra"
)

func (a *App) workspacesCmd() *cobra.Command {
	var name string
	var live bool
	add := &cobra.Command{
		Use: "add [DIR]", Short: "add a project to the workspace",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			res, err := a.p.Workspaces.Add(dir, name, live)
			if err != nil {
				return err
			}
			a.reportAdd(res)
			// stdout: the host path only, so $(tau workspaces add ...) works in scripts
			fmt.Fprintln(a.Stdout, res.Entry.Host)
			return nil
		},
	}
	add.Flags().StringVar(&name, "name", "", "name the entry `NAME` (default: the directory's name)")
	add.Flags().BoolVar(&live, "live", false, "mount the real directory: the agent edits your files")

	ls := &cobra.Command{Use: "list", Short: "list workspace projects", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		entries, err := a.p.Workspaces.List()
		if err != nil {
			return err
		}
		rows := make([][]string, len(entries))
		for i, e := range entries {
			rows[i] = []string{e.Name, string(e.Kind), e.Container, e.Host}
		}
		a.profileTable([]render.Column{{Title: "NAME"}, {Title: "KIND"}, {Title: "AGENT SEES"}, {Title: "HOST PATH"}}, rows)
		return nil
	}}

	rm := &cobra.Command{Use: "rm NAME", Aliases: []string{"remove"}, Short: "remove a project from the workspace", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		e, err := a.p.Workspaces.Remove(args[0])
		if err != nil {
			return err
		}
		if e.Kind == workspace.Live {
			a.note("unregistered %s: your directory %s is untouched", e.Name, e.Host)
			a.restartNote()
		} else {
			a.note("removed the copy %s: the original is untouched; edits the agent made to the copy are gone", e.Name)
		}
		return nil
	}}

	cdc := &cobra.Command{Use: "cd [NAME]", Short: "print a project's directory on this machine", Args: cobra.MaximumNArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		n := ""
		if len(args) == 1 {
			n = args[0]
		}
		p, err := a.p.Workspaces.Path(n)
		if err != nil {
			return err
		}
		fmt.Fprintln(a.Stdout, p)
		return nil
	}}
	return parent("workspaces", "manage workspace projects", add, ls, rm, cdc)
}

// reportAdd tells the person what Add did. Everything goes to stderr.
func (a *App) reportAdd(r workspace.Result) {
	e := r.Entry
	switch {
	case e.Kind == workspace.Live && r.Action == workspace.Unchanged:
		a.note("%s is already live", e.Name)
	case e.Kind == workspace.Live:
		a.note("added %s: %s will appear at %s", e.Name, e.Host, e.Container)
		a.note("WARNING: a live directory is mounted read/write. The agent can edit or delete your files.")
		a.restartNote()
	case r.Action == workspace.Refreshed:
		a.note("refreshed %s from its source: %s", e.Name, e.Container)
	default:
		a.note("added %s: %s", e.Name, e.Container)
	}
}

// restartNote says when a change to the mounts takes effect.
func (a *App) restartNote() {
	if st, err := a.tau.Container.State(); err == nil && st.Running {
		a.note("applies on the next tau restart (running sessions will be lost)")
		return
	}
	a.note("applies on the next tau start")
}
