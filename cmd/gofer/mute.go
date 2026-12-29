package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/TangoEnSkai/gofer/internal/gatherers/github"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/termtext"
)

const (
	defaultMuteDays = 14
	maxMuteDays     = 365
)

// prRef matches the address of a pull request, or owner/repo#123.
var prRef = regexp.MustCompile(`^(?:https://[\w.-]+/([\w.-]+/[\w.-]+)/pull/([1-9][0-9]{0,8})(?:[/?#].*)?|([\w.-]+/[\w.-]+)#([1-9][0-9]{0,8}))$`)

func parsePR(s string) (repo string, number int, err error) {
	m := prRef.FindStringSubmatch(s)
	if m == nil {
		return "", 0, usageError(fmt.Errorf("%q is not a pull request; want its address, or owner/repo#123", termtext.Clean(s)))
	}
	number, err = strconv.Atoi(m[2] + m[4]) // at most 9 digits
	return m[1] + m[3], number, err
}

// nameAnd validates a routine name followed by at least minArgs and at most
// maxArgs pull requests.
func nameAnd(minArgs, maxArgs int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if n := len(args) - 1; n < minArgs || n > maxArgs {
			return usageError(fmt.Errorf("usage: %s", cmd.UseLine()))
		}
		return oneName(cmd, args[:1])
	}
}

func newRoutineMuteCmd(a *app) *cobra.Command {
	var days int
	cmd := &cobra.Command{
		Use:   "mute <name> [pull-request]",
		Short: "Leave a pull request out of a digest for a while, or list the muted ones",
		Long: "Mute leaves one of your pull requests out of the digest and its notification. It\n" +
			"comes back when the time is over, or earlier when somebody else comments or\n" +
			"reviews, or when its CI starts to fail. The digest says how many are muted.\n" +
			"Nothing changes on GitHub.\n\n" +
			"Without a pull request, mute lists the muted ones.",
		Example: "  gofer routine mute pr-digest octo-org/widgets#42\n" +
			"  gofer routine mute pr-digest https://github.com/octo-org/widgets/pull/42 --days 30\n" +
			"  gofer routine mute pr-digest",
		Args: nameAnd(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if cmd.Flags().Changed("days") {
					return usageError(errors.New("--days needs a pull request to mute"))
				}
				return listMutes(cmd, args[0])
			}
			if days < 1 || days > maxMuteDays {
				return usageError(fmt.Errorf("--days must be between 1 and %d, got %d", maxMuteDays, days))
			}
			return a.mute(cmd, args[0], args[1], days)
		},
	}
	cmd.Flags().IntVar(&days, "days", defaultMuteDays, "how long to mute it")
	return cmd
}

func newRoutineUnmuteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "unmute <name> <pull-request>",
		Short:   "Show a muted pull request in the digest again",
		Example: "  gofer routine unmute pr-digest octo-org/widgets#42",
		Args:    nameAnd(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return unmute(cmd, args[0], args[1])
		},
	}
}

func (a *app) mute(cmd *cobra.Command, name, ref string, days int) error {
	repo, number, err := parsePR(ref)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
	defer cancel()
	env := routineEnvFrom(ctx)
	cfg, err := a.loadConfig()
	if err != nil {
		return usageError(err)
	}
	spec, err := findSpec(name, false)
	if errors.Is(err, fs.ErrNotExist) {
		// It may be run with --bundled.
		if bundled, berr := findSpec(name, true); berr == nil {
			spec, err = bundled, nil
		}
	}
	if err != nil {
		return err
	}
	if spec.Gatherer != github.Name {
		return usageError(fmt.Errorf("%s has nothing to mute: only a digest of open pull requests does", name))
	}
	now := env.now()
	m, err := github.NewMute(ctx, env.github(cfg), repo, number, now, now.AddDate(0, 0, days))
	if err != nil {
		return err
	}
	store, err := env.store()
	if err != nil {
		return err
	}
	mutes, err := store.Mutes(name)
	if err != nil {
		return err
	}
	// Muting again starts anew. Ones that have run out are forgotten.
	mutes = slices.DeleteFunc(mutes, func(o runs.Mute) bool { return o.Is(repo, number) || !now.Before(o.Until) })
	if err := store.SetMutes(name, append(mutes, m)); err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "muted %s#%d (%s) until %s\n"+
		"It comes back earlier when somebody else comments or reviews, or when its CI starts to fail.\n",
		m.Repo, m.Number, termtext.Clean(m.Title), m.Until.Local().Format("Mon 2006-01-02"))
	return nil
}

func unmute(cmd *cobra.Command, name, ref string) error {
	repo, number, err := parsePR(ref)
	if err != nil {
		return err
	}
	store, err := routineEnvFrom(cmd.Context()).store()
	if err != nil {
		return err
	}
	mutes, err := store.Mutes(name)
	if err != nil {
		return err
	}
	rest := slices.DeleteFunc(slices.Clone(mutes), func(m runs.Mute) bool { return m.Is(repo, number) })
	if len(rest) == len(mutes) {
		return fmt.Errorf("%s#%d is not muted in %s; list the muted ones with: gofer routine mute %s", repo, number, name, name)
	}
	if err := store.SetMutes(name, rest); err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s#%d is in the next digest again\n", repo, number)
	return nil
}

func listMutes(cmd *cobra.Command, name string) error {
	env, out := routineEnvFrom(cmd.Context()), cmd.OutOrStdout()
	store, err := env.store()
	if err != nil {
		return err
	}
	mutes, err := store.Mutes(name)
	if err != nil {
		return err
	}
	mutes = slices.DeleteFunc(mutes, func(m runs.Mute) bool { return !env.now().Before(m.Until) })
	if len(mutes) == 0 {
		fmt.Fprintf(out, "nothing is muted in %s\n", name)
		return nil
	}
	slices.SortFunc(mutes, func(a, b runs.Mute) int {
		return cmp.Or(a.Until.Compare(b.Until), cmp.Compare(a.Repo, b.Repo), a.Number-b.Number)
	})
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PULL REQUEST\tUNTIL\tTITLE")
	for _, m := range mutes {
		fmt.Fprintf(tw, "%s#%d\t%s\t%s\n", m.Repo, m.Number, m.Until.Local().Format("Mon 2006-01-02"), firstLine(termtext.Clean(m.Title)))
	}
	return tw.Flush()
}

// endMutes forgets the mutes that rec's run did not apply, because something
// has happened to the pull request or because it is not open any more. Without
// this, `gofer routine mute` would go on listing them.
func endMutes(store runs.Store, name string, rec runs.Record) error {
	mutes, err := store.Mutes(name)
	if err != nil || len(mutes) == 0 || rec.Status == runs.StatusFailed {
		return err
	}
	ended := func(m runs.Mute) bool {
		if m.At.After(rec.StartedAt) {
			return false // muted while the run was going on
		}
		i := slices.IndexFunc(rec.Items, func(it runs.Item) bool { return m.Is(it.Repo, it.Number) })
		if i < 0 || rec.Items[i].Category == github.Muted {
			return false
		}
		// It is also listed when its details could not be read.
		url := rec.Items[i].URL
		return !slices.ContainsFunc(rec.ItemErrors, func(e runs.ItemError) bool { return e.Target == url })
	}
	rest := slices.DeleteFunc(slices.Clone(mutes), ended)
	if len(rest) == len(mutes) {
		return nil
	}
	return store.SetMutes(name, rest)
}
