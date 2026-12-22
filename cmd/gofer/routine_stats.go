package main

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/TangoEnSkai/gofer/internal/launchd"
	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/runs"
)

// maxStatsDays bounds --days; the history keeps runs.DefaultKeep runs anyway.
const maxStatsDays = 90

func newRoutineStatsCmd() *cobra.Command {
	var days int
	cmd := &cobra.Command{
		Use:   "stats <name>",
		Short: "Compare a routine's schedule with the runs that happened",
		Long: "Stats lists every scheduled time of the last days and what came of it: a\n" +
			"delivered digest (ok or partial), a failed run and why, or no run at all, for\n" +
			"example because the Mac was off. Runs started by hand do not count. When the Mac\n" +
			"sleeps through several scheduled times, launchd runs the routine once on wake.",
		Example: "  gofer routine stats pr-digest --days 14",
		Args:    oneName,
		RunE: func(cmd *cobra.Command, args []string) error {
			return routineStats(cmd, args[0], days)
		},
	}
	cmd.Flags().IntVar(&days, "days", 7, "number of days to look back")
	return cmd
}

// slot is one scheduled time and the run that served it, if any.
type slot struct {
	at  time.Time
	run *runs.Record
}

func (s slot) delivered() bool { return s.run != nil && s.run.Status != runs.StatusFailed }

// slots pairs each scheduled time with the first scheduled run between it and
// the next one. recs may be in any order.
func slots(times []time.Time, recs []runs.Record) []slot {
	out := make([]slot, len(times))
	for i, at := range times {
		out[i].at = at
		for _, r := range recs {
			if r.Trigger != runs.TriggerSchedule || r.StartedAt.Before(at) || i+1 < len(times) && !r.StartedAt.Before(times[i+1]) {
				continue
			}
			if out[i].run == nil || r.StartedAt.Before(out[i].run.StartedAt) {
				out[i].run = &r
			}
		}
	}
	return out
}

func routineStats(cmd *cobra.Command, name string, days int) error {
	if days < 1 || days > maxStatsDays {
		return usageError(fmt.Errorf("--days must be between 1 and %d, got %d", maxStatsDays, days))
	}
	env := routineEnvFrom(cmd.Context())
	dir, err := routine.DefaultDir()
	if err != nil {
		return err
	}
	spec, err := loadSpec(dir, name)
	if err != nil {
		return err
	}
	schedule, err := launchd.ParseSchedule(spec.Schedule)
	if err != nil {
		return fmt.Errorf("routine %s: %w", name, err)
	}
	store, err := env.store()
	if err != nil {
		return err
	}
	recs, err := store.List(name, 0)
	if err != nil {
		return err
	}

	out, now := cmd.OutOrStdout(), env.now()
	since, ok := trackedSince(env.launchd, name, recs)
	if !ok {
		fmt.Fprintf(out, "%s is not scheduled and has no scheduled runs; schedule it with: gofer routine add %s\n", name, name)
		return nil
	}
	if from := now.AddDate(0, 0, -days); from.After(since) {
		since = from
	}
	all := slots(launchd.Times(schedule, since, now), recs)
	delivered := 0
	for _, s := range all {
		if s.delivered() {
			delivered++
		}
	}
	fmt.Fprintf(out, "%s: %d of %d scheduled runs delivered since %s\n", name, delivered, len(all), since.Local().Format("Mon 2006-01-02 15:04"))
	if len(all) == 0 {
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SCHEDULED\tRESULT\tSTARTED\tDETAIL")
	for i, s := range all {
		result, started, detail := "no run", "-", "the Mac was off, asleep until the next run, or logged out"
		switch {
		case s.run != nil:
			result, started, detail = s.run.Status, startedAt(s), s.run.Headline
			if s.run.Status == runs.StatusFailed {
				detail = firstLine(s.run.Error)
			} else if s.run.Fallback != "" {
				detail += " (signals only)"
			}
		case i == len(all)-1 && now.Sub(s.at) < networkWait+runTimeout:
			result, detail = "pending", "may still be running"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.at.Format("Mon 2006-01-02 15:04"), result, started, detail)
	}
	return tw.Flush()
}

// startedAt formats when s ran, with the date when that is another day.
func startedAt(s slot) string {
	at := s.run.StartedAt.Local()
	if at.Format(time.DateOnly) == s.at.Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("2006-01-02 15:04")
}

// trackedSince returns the time from which every scheduled run should have a
// record: the first scheduled run on record or the installation of the
// launchd agent, whichever is earlier. A full history has lost its oldest
// runs, so it only counts from the oldest one kept.
func trackedSince(m launchd.Manager, name string, recs []runs.Record) (time.Time, bool) {
	var since time.Time
	if path, err := m.PlistPath(name); err == nil {
		if fi, err := os.Stat(path); err == nil {
			since = fi.ModTime()
		}
	}
	for _, r := range recs {
		if r.Trigger == runs.TriggerSchedule && (since.IsZero() || r.StartedAt.Before(since)) {
			// The run belongs to the scheduled minute it started in.
			since = r.StartedAt.Truncate(time.Minute)
		}
	}
	if n := len(recs); n >= runs.DefaultKeep && recs[n-1].StartedAt.After(since) {
		since = recs[n-1].StartedAt.Truncate(time.Minute)
	}
	return since, !since.IsZero()
}
