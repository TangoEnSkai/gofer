package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/adk/v2/model"

	"github.com/TangoEnSkai/gofer/internal/notify"
	"github.com/TangoEnSkai/gofer/internal/ratelimit"
	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/termtext"
)

// runTimeout bounds one routine run, so a hung gh or model call cannot keep
// a launchd job alive until the next one starts.
const runTimeout = 15 * time.Minute

func newRoutineRunCmd(a *app) *cobra.Command {
	var dryRun bool
	var opts runOptions
	cmd := &cobra.Command{
		Use:   "run <name>",
		Short: "Run a routine once",
		Long: "Run gathers the routine's data, asks the model once to judge it, and saves the\n" +
			"digest and a run record, also when the run fails (exit code 1). It then posts a\n" +
			"notification per the routine's notify policy. Without an API key, or when the\n" +
			"model call fails, fixed rules sort the data instead and the digest says so.\n" +
			"--bundled runs the routine as shipped with gofer, so you can try it before you\n" +
			"schedule it. --dry-run only gathers and prints what the model would see; it\n" +
			"needs no API key and saves nothing.",
		Example: "  gofer routine run pr-digest --bundled\n  gofer routine run pr-digest --dry-run\n  gofer routine run pr-digest --no-notify",
		Args:    oneName,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.bundled && opts.scheduled {
				return usageError(errors.New("--bundled is for trying a routine and cannot be combined with --scheduled"))
			}
			if dryRun && opts.output.json() {
				return usageError(errors.New("--dry-run has no JSON output"))
			}
			if dryRun {
				return a.routineDryRun(cmd, args[0], opts.bundled)
			}
			return a.routineRun(cmd, args[0], opts)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "gather and print the judge's instruction and input; no model call")
	cmd.Flags().BoolVar(&opts.noNotify, "no-notify", false, "do not post a notification")
	cmd.Flags().BoolVar(&opts.bundled, "bundled", false, "use the spec shipped with gofer; no spec file is needed or written")
	cmd.Flags().BoolVar(&opts.scheduled, "scheduled", false, "the run was started by launchd: wait for the network, and count it in stats")
	addOutputFlag(cmd, &opts.output)
	return cmd
}

// runOptions are the flags of `gofer routine run`.
type runOptions struct {
	noNotify  bool // post no notification
	bundled   bool // use the spec shipped with gofer
	scheduled bool // launchd started the run
	output    format
}

// routineDryRun prints what the judge would see. It needs no API key, but it
// does query GitHub, so it applies the config's excluded owners.
func (a *app) routineDryRun(cmd *cobra.Command, name string, bundled bool) error {
	ctx := cmd.Context()
	env := routineEnvFrom(ctx)
	cfg, err := a.loadConfig()
	if err != nil {
		return usageError(err)
	}
	spec, err := findSpec(name, bundled)
	if err != nil {
		return err
	}
	reg, err := env.registry(cfg)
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
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	progress, finish := a.progressLine(cmd.ErrOrStderr(), false)
	res, err := routine.Run(ctx, spec, reg, nil, routine.RunOptions{DryRun: true, Deps: routine.Deps{Clock: env.now, Mutes: mutes, Progress: progress}})
	finish()
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "## Judge instruction\n\n%s\n\n## Judge input (%d bytes)\n\n%s\n", res.Instruction, len(res.Prompt), res.Prompt)
	fmt.Fprintf(cmd.ErrOrStderr(), "dry run of %s: gathered in %s; no model call, nothing saved\n", name, res.Duration.Round(time.Millisecond))
	return nil
}

// routineRun runs the named routine once. It always saves a run record and a
// digest, a short failure digest when the run fails, so that latest.md
// matches the newest run; then it notifies per the routine's policy.
//
// A person who mistypes a routine's name only gets the error. A scheduled run
// without a spec is recorded, because nobody is there to read the error.
func (a *app) routineRun(cmd *cobra.Command, name string, opts runOptions) error {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	// launchd stops a job with SIGTERM, at logout for example, and waits
	// before it kills it. That is enough time to record the run.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	env := routineEnvFrom(ctx)
	if !opts.scheduled {
		if _, err := findSpec(name, opts.bundled); errors.Is(err, fs.ErrNotExist) || opts.bundled && err != nil {
			return err
		}
	}
	store, err := env.store()
	if err != nil {
		return err
	}

	started, t0 := env.now(), time.Now()
	previous, err := store.LastDelivered(name)
	if err != nil {
		fmt.Fprintf(errOut, "gofer: warning: the digest will not show what has changed: %v\n", err)
	}
	mutes, err := store.Mutes(name)
	if err != nil {
		fmt.Fprintf(errOut, "gofer: warning: nothing is muted in this digest: %v\n", err)
	}
	progress, finish := a.progressLine(errOut, opts.scheduled)
	deps := routine.Deps{Clock: env.now, Previous: previous, Mutes: mutes, Progress: progress}
	o := a.execRoutine(ctx, env, name, deps, opts, errOut)
	finish()
	stopped := ctx.Err() != nil && o.err != nil
	if stopped {
		o.err = fmt.Errorf("the run was stopped (%w): %w", context.Cause(ctx), o.err)
	}
	rec := o.record(name, started, started.Add(time.Since(t0)))
	rec.Trigger = runs.TriggerManual
	if opts.scheduled {
		rec.Trigger = runs.TriggerSchedule
	}
	digest := o.res.Digest.Markdown
	if o.err != nil {
		digest = failureDigest(name, started, o.err)
	}

	paths, saveErr := store.Save(rec, digest)
	if saveErr == nil {
		if err := store.Prune(name, runs.DefaultKeep); err != nil {
			fmt.Fprintf(errOut, "gofer: warning: prune run history: %v\n", err)
		}
		if err := endMutes(store, name, rec); err != nil {
			fmt.Fprintf(errOut, "gofer: warning: %v\n", err)
		}
	}
	// Whoever stopped the run knows about it, or is logging out.
	if !opts.noNotify && !stopped {
		notifyRun(ctx, env.notifier, o.spec, name, rec, o.res.Digest.Attention, errOut)
	}

	rec.ID = paths.ID
	printErr := a.printRun(out, opts.output, rec, digest)
	if saveErr == nil {
		fmt.Fprintf(errOut, "%s: %s in %s · %d model call(s) · %d tokens · %s\n",
			name, rec.Status, rec.Duration().Round(100*time.Millisecond), rec.ModelCalls, rec.Tokens.Total, paths.Digest)
	}
	if rec.Fallback != "" {
		fmt.Fprintf(errOut, "gofer: warning: signals-only digest: %s\n", rec.Fallback)
		if o.noKey {
			fmt.Fprintf(errOut, "gofer: to have the model judge it, %s\n", keyHint)
		}
	}
	return errors.Join(o.err, saveErr, printErr)
}

// outcome is the result of executing a routine, successful or not.
type outcome struct {
	spec  *routine.Spec // nil when the spec could not be loaded
	model string        // "" when none was used
	noKey bool          // there was no API key, so no model
	res   routine.Result
	err   error
}

// execRoutine loads the config and spec, builds the rate-limited judge model,
// and runs the routine. Without an API key the routine runs without a model
// (ADR-0008). Config problems are usage errors (exit code 2), as for the
// other commands. A scheduled run first waits for GitHub.
func (a *app) execRoutine(ctx context.Context, env routineEnv, name string, deps routine.Deps, opts runOptions, errOut io.Writer) (o outcome) {
	cfg, err := a.loadConfig()
	if err != nil {
		o.err = usageError(err)
		return o
	}
	spec, err := findSpec(name, opts.bundled)
	if err != nil {
		o.err = err
		return o
	}
	o.spec = &spec

	reg, err := env.registry(cfg)
	if err != nil {
		o.err = err
		return o
	}
	if opts.scheduled {
		waitForGitHub(ctx, env.github(cfg), env.wait, env.poll, errOut)
	}
	ropts := routine.RunOptions{Deps: deps}
	var m model.LLM
	if cred, err := a.resolveCredential(ctx); err != nil {
		o.noKey, ropts.NoModel = true, err.Error()
	} else {
		// --model beats the spec, which beats the config file.
		o.model = cfg.Model
		if spec.Model != "" && a.model == "" {
			o.model = spec.Model
		}
		if m, err = a.newModel(ctx, o.model, cred.Key); err != nil {
			o.err = err
			return o
		}
		// One limiter per process (ratelimit package doc); a run has one judge.
		limiter := a.limiter
		if limiter == nil {
			limiter = ratelimit.NewLimiter(cfg.Limits.RequestsPerMinute)
		}
		m = ratelimit.Wrap(m, limiter)
	}
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	o.res, o.err = routine.Run(ctx, spec, reg, m, ropts)
	return o
}

// record describes the run for the history store.
func (o outcome) record(name string, started, finished time.Time) runs.Record {
	d := o.res.Digest
	rec := runs.Record{
		Routine:    name,
		StartedAt:  started,
		FinishedAt: finished,
		Status:     runs.StatusOK,
		Model:      o.model,
		ModelCalls: o.res.ModelCalls,
		Fallback:   o.res.Fallback,
		Counts:     d.Counts,
		Headline:   d.Headline,
		Items:      d.Items,
		Version:    version,
	}
	if u := o.res.Usage; u != nil {
		rec.Tokens = runs.Tokens{
			Prompt:     int(u.PromptTokenCount),
			Candidates: int(u.CandidatesTokenCount),
			Total:      int(u.TotalTokenCount),
		}
	}
	for _, e := range d.ItemErrors {
		rec.ItemErrors = append(rec.ItemErrors, runs.ItemError{Target: e.Target, Error: e.Error})
	}
	switch {
	case o.err != nil:
		rec.Status, rec.Error, rec.Headline = runs.StatusFailed, o.err.Error(), "Run failed"
	case len(rec.ItemErrors) > 0 || rec.Fallback != "":
		rec.Status = runs.StatusPartial
	}
	return rec
}

// failureDigest is the digest saved for a failed run.
func failureDigest(name string, started time.Time, err error) string {
	return fmt.Sprintf("# %s · run failed · %s\n\n```\n%s\n```\n\nCheck the setup with `gofer doctor`; recent runs: `gofer routine logs %s`.\n",
		name, started.Local().Format("Mon 2006-01-02 15:04"), termtext.Clean(err.Error()), name)
}

// notifyRun posts a notification when the routine's policy asks for one. A
// routine whose spec could not be loaded uses the default policy, on-action,
// which notifies on failure. A notifier error is only a warning.
func notifyRun(ctx context.Context, n notify.Notifier, spec *routine.Spec, name string, rec runs.Record, attention bool, errOut io.Writer) {
	policy := notify.OnAction
	if spec != nil {
		if p, err := notify.ParsePolicy(string(spec.Notify)); err == nil {
			policy = p
		}
	}
	if !notify.ShouldNotify(policy, rec.Status, attention) {
		return
	}
	msg := notify.Notification{Title: "gofer · " + name, Subtitle: rec.Headline, Body: notify.Summary(rec.Counts)}
	switch {
	case rec.Status == runs.StatusFailed:
		msg.Body = firstLine(rec.Error)
	case rec.Fallback != "":
		msg.Body += " · signals only, no model"
	}
	// A notification posted by osascript cannot be clicked, so it ends with
	// the command that shows the details.
	msg.Body += " → gofer routine show " + name
	if err := n.Notify(ctx, msg); err != nil {
		fmt.Fprintf(errOut, "gofer: warning: %v\n", err)
	}
}
