package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ossyrian/tau/internal/effort"
	"github.com/ossyrian/tau/internal/render"
	"github.com/spf13/cobra"
)

func (a *App) effortsCmd() *cobra.Command {
	newCmd := &cobra.Command{Use: "new NAME", Short: "start an effort with an empty log; prints the log's path", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		e, err := a.p.Efforts.New(args[0])
		if err != nil {
			return err
		}
		a.note("started the effort %s; tau new --effort %s starts a session on it", e.Name, e.Name)
		fmt.Fprintln(a.Stdout, e.Path)
		return nil
	}}

	ls := &cobra.Command{Use: "list", Short: "list efforts", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		list, err := a.p.Efforts.List()
		if err != nil {
			return err
		}
		rows := make([][]string, len(list))
		for i, e := range list {
			last := render.None
			if !e.Last.IsZero() {
				last = render.Ago(time.Now(), e.Last)
			}
			rows[i] = []string{e.Name, e.Created, strconv.Itoa(e.Events), last, cmp.Or(strings.Join(e.Sessions, ", "), render.None)}
		}
		a.profileTable([]render.Column{{Title: "NAME"}, {Title: "CREATED"}, {Title: "EVENTS"}, {Title: "LAST EVENT"}, {Title: "SESSIONS"}}, rows)
		return nil
	}}

	show := &cobra.Command{Use: "show NAME", Short: "show an effort's log as a table", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		log, err := a.p.Efforts.Read(args[0])
		if err != nil {
			return err
		}
		titles := log.Columns()
		cols := make([]render.Column, len(titles))
		for i, c := range titles {
			cols[i] = render.Column{Title: c}
		}
		rows := make([][]string, len(log.Events))
		for i, e := range log.Events {
			rows[i] = log.Cells(e, time.Local)
		}
		a.out().Table(cols, rows)
		for _, n := range log.Bad {
			a.note("line %d of %s is not an event; tau efforts migrate %s types the lines of an older log", n, log.File, log.Name)
		}
		return nil
	}}

	activate := &cobra.Command{Use: "activate EFFORT SESSION", Short: "have a session, and the subagents it shares its effort with, work on an effort", Args: cobra.ExactArgs(2), RunE: func(_ *cobra.Command, args []string) error {
		e, err := a.p.ActivateEffort(args[0], args[1])
		if err != nil {
			return err
		}
		a.out().Done("activated", e.Name, "for "+args[1])
		return nil
	}}

	deactivate := &cobra.Command{Use: "deactivate SESSION", Short: "have a session work on no effort", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		was, ok, err := a.p.DeactivateEffort(args[0])
		if err != nil {
			return err
		}
		if !ok {
			a.note("%s works on no effort", args[0])
			return nil
		}
		a.out().Done("deactivated", was.Name, "for "+args[0])
		return nil
	}}

	pathCmd := &cobra.Command{Use: "path NAME", Short: "print an effort's log path on this machine", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		e, err := a.p.Efforts.Get(args[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(a.Stdout, e.Path)
		return nil
	}}

	var events, to string
	feedback := &cobra.Command{
		Use: "feedback EFFORT NOTE...", Short: "send a session one-time feedback on events of an effort's log",
		Long: "Send a session one-time feedback on events of an effort's log. The feedback steers the agent and is not written to the log. Without --to, a new session starts with it.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			got, err := a.p.SendFeedback(args[0], splitList(events), strings.Join(args[1:], " "), to)
			if err != nil {
				return err
			}
			a.out().Done("sent feedback to", got, "")
			return nil
		},
	}
	feedback.Flags().StringVar(&events, "events", "", "the events' `ID,ID`, as in the ID column of tau efforts show")
	feedback.Flags().StringVar(&to, "to", "", "the session `NAME` (default: a new session)")

	annotate := &cobra.Command{
		Use: "annotate EFFORT EVENT good|bad|neutral [COMMENT...]", Short: "write your verdict on an event to an effort's log",
		Long: "Write your verdict on an event to an effort's log, with a comment. EVENT is the ID in tau efforts show. A neutral verdict needs a comment. To have a session act on it, send the session feedback.",
		Args: cobra.MinimumNArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			verdict, ok := map[string]string{"good": effort.Good, "bad": effort.Bad, "neutral": effort.Neutral}[args[2]]
			if !ok {
				return fmt.Errorf("verdict %q: give good, bad or neutral", args[2])
			}
			e, err := a.p.Efforts.Annotate(args[0], args[1], verdict, strings.Join(args[3:], " "))
			if err != nil {
				return err
			}
			a.out().Done("annotated", "event "+effort.Short(e.Event), effort.VerdictText(e.Verdict)+", as event "+effort.Short(e.ID))
			log, err := a.p.Efforts.Read(args[0])
			if err != nil {
				return err
			}
			if by, ok := log.SupersededBy(e.Event); ok {
				a.note("event %s no longer holds: event %s superseded it", effort.Short(e.Event), effort.Short(by))
			}
			return nil
		},
	}

	comment := &cobra.Command{
		Use: "comment EFFORT COMMENT...", Short: "write your comment on an effort to its log",
		Long: "Write your comment on an effort as a whole to its log. To have a session act on it, send the session feedback.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			e, err := a.p.Efforts.Comment(args[0], strings.Join(args[1:], " "))
			if err != nil {
				return err
			}
			a.out().Done("commented on", args[0], "as event "+effort.Short(e.ID))
			return nil
		},
	}

	migrate := &cobra.Command{
		Use: "migrate EFFORT", Short: "type the lines of a log written before events had types",
		Long: "Rewrite a log written before events had types: each decision becomes a decided event with an id, and start lines go. The old log stays next to it as <file>.pre-migrate.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := a.p.Efforts.Migrate(args[0])
			if err != nil {
				return err
			}
			if m.Backup == "" {
				a.note("%s holds only events; nothing to migrate", args[0])
				return nil
			}
			a.out().Done("migrated", args[0], fmt.Sprintf("%d decisions typed, %d start lines dropped; the old log is %s", m.Decisions, m.Starts, m.Backup))
			return nil
		},
	}

	return parent("efforts", "manage efforts and their logs", newCmd, ls, show, activate, deactivate, pathCmd, feedback, annotate, comment, migrate)
}

// splitList reads "a, b" as a and b.
func splitList(s string) []string {
	var out []string
	for f := range strings.SplitSeq(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// effortFor resolves the effort a new session works on. A name that matches
// no effort brings up the choice of the efforts like it, or a new one, when a
// person is at the terminal; otherwise it is an error that names them.
func (a *App) effortFor(query string) (string, error) {
	if query == "" {
		return "", nil
	}
	if _, err := a.p.Efforts.Get(query); err == nil {
		return query, nil
	}
	matches, err := a.p.Efforts.Matches(query)
	if err != nil {
		return "", err
	}
	if !a.Interactive || a.ChooseEffort == nil {
		if len(matches) > 0 {
			return "", fmt.Errorf("no effort %q; did you mean %s? tau efforts new %s creates it", query, strings.Join(matches, ", "), query)
		}
		return "", fmt.Errorf("no effort %q; tau efforts new %s creates it", query, query)
	}
	choice, err := a.ChooseEffort(query, matches)
	if err != nil {
		return "", err
	}
	switch {
	case choice.Name == "":
		return "", errors.New("no effort chosen: no session started")
	case choice.New:
		if _, err := a.p.Efforts.New(choice.Name); err != nil {
			return "", err
		}
		a.note("started the effort %s", choice.Name)
	}
	return choice.Name, nil
}
