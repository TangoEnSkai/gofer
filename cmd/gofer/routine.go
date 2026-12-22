package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/TangoEnSkai/gofer/internal/config"
	"github.com/TangoEnSkai/gofer/internal/credentials"
	"github.com/TangoEnSkai/gofer/internal/gatherers/github"
	"github.com/TangoEnSkai/gofer/internal/launchd"
	"github.com/TangoEnSkai/gofer/internal/notify"
	"github.com/TangoEnSkai/gofer/internal/result"
	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

// routineEnv is what `gofer routine` and doctor's routine checks touch
// outside the process, besides what app already injects (API key, model,
// limiter). Zero fields use the real system.
type routineEnv struct {
	gh       gh.Runner       // nil: the gh binary
	notifier notify.Notifier // nil: osascript
	launchd  launchd.Manager // zero: ~/Library/LaunchAgents and launchctl
	runsDir  string          // "": runs.DefaultDir()
	// executable returns the gofer path for launchd; nil means
	// launchd.StableExecutable.
	executable func() (string, error)
	// keychain looks up the API key in the Keychain only, as a launchd job
	// has no GEMINI_API_KEY; nil means the real Keychain.
	keychain func(context.Context) (credentials.Credential, error)
	now      func() time.Time // nil: time.Now
	// browse opens web pages; nil means the default browser.
	browse func(ctx context.Context, urls ...string) error
	// How long and how often a scheduled run tries to reach GitHub; zero
	// means networkWait and networkPoll.
	wait, poll time.Duration
}

// routineEnvKey is the context key under which tests supply a *routineEnv.
type routineEnvKey struct{}

// routineEnvFrom returns the routineEnv in ctx, or the real system's, with
// defaults filled in.
func routineEnvFrom(ctx context.Context) routineEnv {
	var e routineEnv
	if p, ok := ctx.Value(routineEnvKey{}).(*routineEnv); ok && p != nil {
		e = *p
	}
	if e.notifier == nil {
		e.notifier = notify.OSAScript{}
	}
	if e.executable == nil {
		e.executable = launchd.StableExecutable
	}
	if e.keychain == nil {
		e.keychain = credentials.Resolver{Getenv: func(string) string { return "" }}.Resolve
	}
	if e.now == nil {
		e.now = time.Now
	}
	if e.browse == nil {
		e.browse = browse
	}
	e.wait = cmp.Or(e.wait, networkWait)
	e.poll = cmp.Or(e.poll, networkPoll)
	return e
}

// store returns the run history store.
func (e routineEnv) store() (runs.Store, error) {
	dir := e.runsDir
	if dir == "" {
		var err error
		if dir, err = runs.DefaultDir(); err != nil {
			return runs.Store{}, err
		}
	}
	return runs.Store{Dir: dir}, nil
}

// github returns the GitHub client of a run. It never queries cfg's excluded
// owners.
func (e routineEnv) github(cfg config.Config) *gh.Client {
	return gh.New(e.gh).Excluding(cfg.ExcludeOwners...)
}

// registry returns the registered gatherers.
func (e routineEnv) registry(cfg config.Config) (*routine.Registry, error) {
	var reg routine.Registry
	client := e.github(cfg)
	for _, g := range []routine.Gatherer{github.New(client), github.NewWeek(client)} {
		if err := reg.Register(g); err != nil {
			return nil, err
		}
	}
	return &reg, nil
}

func newRoutineCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "routine",
		Short: "Schedule and run routines (gather with gh, judge with one model call)",
		Long: "A routine is a YAML spec in $XDG_CONFIG_HOME/gofer/routines (default\n" +
			"~/.config/gofer/routines). `add` schedules it as a launchd agent; each run gathers\n" +
			"data in Go, makes one model call to judge it, saves a digest and a run record\n" +
			"under ~/.local/state/gofer/runs/<name>/, and may post a macOS notification.\n" +
			"Without a usable model it delivers a signals-only digest.",
		Example: "  gofer routine add pr-digest --from-bundled\n" +
			"  gofer routine run pr-digest --dry-run\n" +
			"  gofer routine show pr-digest",
		Args: noArgs,
		RunE: showHelp,
	}
	cmd.AddCommand(
		newRoutineAddCmd(a),
		newRoutineListCmd(),
		newRoutineRemoveCmd(),
		newRoutineRunCmd(a),
		newRoutineLogsCmd(),
		newRoutineShowCmd(a),
		newRoutineOpenCmd(a),
		newRoutineMuteCmd(a),
		newRoutineUnmuteCmd(),
		newRoutineStatsCmd(),
	)
	return cmd
}

// showHelp is the RunE of a command that only groups others. Without one,
// cobra prints the help and exits with 0 before it checks Args, so a
// misspelled subcommand in a script or launchd job would look like a success.
func showHelp(cmd *cobra.Command, _ []string) error { return cmd.Help() }

// noArgs and oneName validate positional arguments as usage errors.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	hint := ""
	if cmd.HasSubCommands() {
		cmd.SuggestionsMinimumDistance = 2
		if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
			hint = "; did you mean " + strings.Join(s, " or ") + "?"
		}
	}
	return usageError(fmt.Errorf("unknown command %q for %q%s", args[0], cmd.CommandPath(), hint))
}

func oneName(cmd *cobra.Command, args []string) error {
	if len(args) != 1 {
		return usageError(fmt.Errorf("%s takes one routine name, got %d arguments", cmd.CommandPath(), len(args)))
	}
	if err := routine.ValidateName(args[0]); err != nil {
		return usageError(err)
	}
	return nil
}

func newRoutineAddCmd(a *app) *cobra.Command {
	var fromBundled, force bool
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Schedule a routine with launchd",
		Long: "Add validates <name>.yaml in the routines directory and installs a launchd agent\n" +
			"that runs `gofer routine run <name> --scheduled` on its schedule. With --from-bundled it\n" +
			"first copies the spec shipped with gofer. Adding again updates the agent.",
		Example: "  gofer routine add pr-digest --from-bundled",
		Args:    oneName,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.routineAdd(cmd, args[0], fromBundled, force)
		},
	}
	cmd.Flags().BoolVar(&fromBundled, "from-bundled", false, "copy the spec bundled with gofer into the routines directory first")
	cmd.Flags().BoolVar(&force, "force", false, "with --from-bundled, overwrite an existing spec that differs from the bundled one")
	return cmd
}

func (a *app) routineAdd(cmd *cobra.Command, name string, fromBundled, force bool) error {
	ctx, out, errOut := cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	env := routineEnvFrom(ctx)
	dir, err := routine.DefaultDir()
	if err != nil {
		return err
	}
	if fromBundled {
		path, copied, err := copyBundled(dir, name, force)
		if err != nil {
			return err
		}
		if copied {
			fmt.Fprintf(out, "copied the bundled spec to %s\n", path)
		}
	}
	spec, err := loadSpec(dir, name)
	if err != nil {
		return err
	}
	// The scheduled runs load the same config, so an invalid one stops here.
	cfg, err := a.loadConfig()
	if err != nil {
		return usageError(err)
	}
	reg, err := env.registry(cfg)
	if err != nil {
		return err
	}
	g, ok := reg.Get(spec.Gatherer)
	if !ok {
		return fmt.Errorf("routine %s: unknown gatherer %q (registered: %s)", name, spec.Gatherer, strings.Join(reg.Names(), ", "))
	}
	if err := g.Validate(spec.With); err != nil {
		return fmt.Errorf("routine %s: invalid with: %w", name, err)
	}
	schedule, err := launchd.ParseSchedule(spec.Schedule)
	if err != nil {
		return fmt.Errorf("routine %s: %w", name, err)
	}
	exe, err := env.executable()
	if err != nil {
		return err
	}
	logPath, err := launchd.DefaultLogPath(name)
	if err != nil {
		return err
	}
	job := launchd.Job{
		Name:       name,
		Executable: exe,
		Args:       jobArgs(a.configPath, name),
		Schedule:   schedule,
		LogPath:    logPath,
		Env:        xdgEnv(),
	}
	if err := env.launchd.Install(ctx, job); err != nil {
		// Do not leave a plist that launchd would load at the next login.
		if uerr := env.launchd.Uninstall(ctx, name); uerr != nil {
			return errors.Join(err, fmt.Errorf("remove the half-installed agent: %w", uerr))
		}
		return err
	}
	plist, err := env.launchd.PlistPath(name)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "scheduled %s (%s, local time) as %s\n", name, spec.Schedule, launchd.Label(name))
	fmt.Fprintf(out, "  agent: %s\n  runs:  %s\n  log:   %s\n", plist, strings.Join(append([]string{exe}, job.Args...), " "), logPath)

	if launchd.VersionedPath(exe) {
		fmt.Fprintf(errOut, "gofer: warning: %s is a versioned path that the next upgrade removes; add the routine again from the package manager's symlink (e.g. /opt/homebrew/bin/gofer)\n", exe)
	}
	if _, err := env.keychain(ctx); err != nil {
		fmt.Fprintf(errOut, "gofer: warning: scheduled runs read the API key from the Keychain, and it has none (%v), so they will deliver signals-only digests; store one with: security add-generic-password -s %s -a %s -w\n",
			err, credentials.KeychainService, credentials.KeychainAccount)
	}
	return nil
}

// jobArgs are the arguments launchd passes to gofer. An explicit --config is
// kept, as an absolute path.
func jobArgs(configPath, name string) []string {
	var args []string
	if configPath != "" {
		path, err := filepath.Abs(configPath)
		if err != nil {
			path = configPath
		}
		args = append(args, "--config", path)
	}
	return append(args, "routine", "run", name, "--scheduled")
}

// xdgVars are the environment variables that move gofer's files.
var xdgVars = []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME"}

// xdgEnv passes the XDG base directories gofer resolves paths from, so the
// launchd job finds the same routines and writes the same history as the
// shell that added it.
func xdgEnv() map[string]string {
	env := map[string]string{}
	for _, k := range xdgVars {
		if v := os.Getenv(k); filepath.IsAbs(v) {
			env[k] = v
		}
	}
	return env
}

// copyBundled writes the bundled spec of name to dir. An existing different
// spec is kept unless force is set. It reports whether it wrote the file.
func copyBundled(dir, name string, force bool) (path string, copied bool, err error) {
	data, err := fs.ReadFile(routine.Bundled, "bundled/"+name+".yaml")
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, usageError(fmt.Errorf("no bundled routine %q (bundled: %s)", name, strings.Join(bundledNames(), ", ")))
	}
	if err != nil {
		return "", false, err
	}
	path = filepath.Join(dir, name+".yaml")
	old, err := os.ReadFile(path)
	switch {
	case err == nil && bytes.Equal(old, data):
		return path, false, nil
	case err == nil && !force:
		return "", false, fmt.Errorf("%s exists and differs from the bundled spec; drop --from-bundled to keep it, or add --force to overwrite it", path)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", false, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", false, err
	}
	return path, true, nil
}

func bundledNames() []string {
	specs, _ := routine.LoadFS(routine.Bundled, "bundled")
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name
	}
	return names
}

// loadSpec loads a spec. A name without a spec is a usage error, which says
// how to add the bundled routine of that name if there is one.
func loadSpec(dir, name string) (routine.Spec, error) {
	spec, err := routine.Load(dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		if _, berr := fs.Stat(routine.Bundled, "bundled/"+name+".yaml"); berr == nil {
			err = fmt.Errorf("%w; try the bundled routine with: gofer routine run %s --bundled, or schedule it with: gofer routine add %s --from-bundled", err, name, name)
		}
		return spec, usageError(err)
	}
	return spec, err
}

// findSpec returns the spec of a routine from the routines directory, or the
// one shipped with gofer.
func findSpec(name string, bundled bool) (routine.Spec, error) {
	if bundled {
		spec, err := routine.LoadBundled(name)
		if errors.Is(err, fs.ErrNotExist) {
			err = usageError(fmt.Errorf("no bundled routine is called %q (bundled: %s)", name, strings.Join(bundledNames(), ", ")))
		}
		return spec, err
	}
	dir, err := routine.DefaultDir()
	if err != nil {
		return routine.Spec{}, err
	}
	return loadSpec(dir, name)
}

func newRoutineListCmd() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List routines with their launchd state and last run",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return routineList(cmd, out)
		},
	}
	addOutputFlag(cmd, &out)
	return cmd
}

func routineList(cmd *cobra.Command, format format) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	env := routineEnvFrom(ctx)
	dir, err := routine.DefaultDir()
	if err != nil {
		return err
	}
	specs, loadErr := routine.LoadDir(dir)
	store, err := env.store()
	if err != nil {
		return err
	}
	if format.json() {
		res := result.Routines{Header: result.NewHeader(), Routines: []result.Routine{}}
		for _, s := range specs {
			res.Routines = append(res.Routines, routineResult(ctx, env.launchd, store, s))
		}
		if loadErr != nil {
			res.Error = loadErr.Error()
		}
		return errors.Join(loadErr, result.Write(out, res))
	}
	if len(specs) == 0 {
		fmt.Fprintf(out, "no routines in %s\nadd one with: gofer routine add <name> --from-bundled (bundled: %s)\n", dir, strings.Join(bundledNames(), ", "))
		return loadErr
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSCHEDULE\tNOTIFY\tLAUNCHD\tLAST RUN")
	for _, s := range specs {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.Name, s.Schedule, s.Notify, launchdState(ctx, env.launchd, s.Name), lastRun(store, s.Name))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	return loadErr
}

func routineResult(ctx context.Context, m launchd.Manager, store runs.Store, s routine.Spec) result.Routine {
	out := result.Routine{Name: s.Name, Description: s.Description, Schedule: s.Schedule, Notify: string(s.Notify)}
	if st, err := m.Status(ctx, s.Name); err != nil {
		out.Launchd.Error = err.Error()
	} else {
		out.Launchd = result.Launchd{Installed: st.Installed, Loaded: st.Loaded, LastExitCode: st.LastExitCode}
	}
	switch recs, err := store.List(s.Name, 1); {
	case err != nil:
		out.LastRunError = err.Error()
	case len(recs) > 0:
		out.LastRun = &result.LastRun{ID: recs[0].ID, StartedAt: recs[0].StartedAt, Status: recs[0].Status}
	}
	return out
}

// launchdState describes a routine's agent in a few words.
func launchdState(ctx context.Context, m launchd.Manager, name string) string {
	st, err := m.Status(ctx, name)
	if err != nil {
		return "error: " + firstLine(err.Error())
	}
	return describeStatus(st)
}

func describeStatus(st launchd.Status) string {
	switch {
	case st.Loaded && st.LastExitCode != nil:
		return fmt.Sprintf("loaded, last exit %d", *st.LastExitCode)
	case st.Loaded:
		return "loaded"
	case st.Installed:
		return "installed, not loaded"
	}
	return "not scheduled"
}

// lastRun describes a routine's newest run record.
func lastRun(store runs.Store, name string) string {
	recs, err := store.List(name, 1)
	switch {
	case err != nil:
		return "error: " + firstLine(err.Error())
	case len(recs) == 0:
		return "never"
	}
	return recs[0].Status + " " + recs[0].StartedAt.Local().Format("2006-01-02 15:04")
}

func newRoutineRemoveCmd() *cobra.Command {
	var purge bool
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Unschedule a routine",
		Long:  "Remove unloads the routine's launchd agent and deletes its plist. The spec and\nrun history are kept; --purge also deletes the spec.",
		Args:  oneName,
		RunE: func(cmd *cobra.Command, args []string) error {
			return routineRemove(cmd, args[0], purge)
		},
	}
	cmd.Flags().BoolVar(&purge, "purge", false, "also delete the routine's spec")
	return cmd
}

func routineRemove(cmd *cobra.Command, name string, purge bool) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	env := routineEnvFrom(ctx)
	if err := env.launchd.Uninstall(ctx, name); err != nil {
		return err
	}
	fmt.Fprintf(out, "unscheduled %s\n", name)
	dir, err := routine.DefaultDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name+".yaml")
	switch {
	case !fileExists(path):
	case purge:
		if err := os.Remove(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "deleted %s\n", path)
	default:
		fmt.Fprintf(out, "kept %s (delete it with --purge)\n", path)
	}
	return nil
}

func newRoutineLogsCmd() *cobra.Command {
	var n int
	var out format
	cmd := &cobra.Command{
		Use:   "logs <name>",
		Short: "Show a routine's recent runs",
		Long: "Logs lists a routine's runs, newest first. STARTED is in local time. The run ID\n" +
			"is in UTC; pass it to `gofer routine show` to read that run's digest.",
		Args: oneName,
		RunE: func(cmd *cobra.Command, args []string) error {
			return routineLogs(cmd, args[0], n, out)
		},
	}
	cmd.Flags().IntVarP(&n, "number", "n", 5, "number of runs to show; 0 shows all")
	addOutputFlag(cmd, &out)
	return cmd
}

func routineLogs(cmd *cobra.Command, name string, n int, format format) error {
	out := cmd.OutOrStdout()
	if n < 0 {
		return usageError(fmt.Errorf("-n must not be negative, got %d", n))
	}
	store, err := routineEnvFrom(cmd.Context()).store()
	if err != nil {
		return err
	}
	recs, err := store.List(name, n)
	if err != nil {
		return err
	}
	if format.json() {
		if recs == nil {
			recs = []runs.Record{}
		}
		return result.Write(out, result.Runs{Header: result.NewHeader(), Routine: name, Runs: recs})
	}
	if len(recs) == 0 {
		fmt.Fprintf(out, "no runs recorded for %s\n", name)
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "RUN\tSTARTED\tSTATUS\tTIME\tCALLS\tTOKENS\tRESULT")
	for _, r := range recs {
		result := notify.Summary(r.Counts)
		if r.Status == runs.StatusFailed {
			result = firstLine(r.Error)
		} else {
			if len(r.ItemErrors) > 0 {
				result += fmt.Sprintf(" (%d item errors)", len(r.ItemErrors))
			}
			if r.Fallback != "" {
				result += " (signals only)"
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%s\n", r.ID, r.StartedAt.Local().Format("Mon 01-02 15:04"), r.Status, r.Duration().Round(100*time.Millisecond), r.ModelCalls, r.Tokens.Total, result)
	}
	return tw.Flush()
}

func newRoutineShowCmd(a *app) *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "show <name> [run-id]",
		Short: "Print a routine's latest digest, or an older one",
		Long: "Show prints the digest of a routine's newest run. With a run ID, which `gofer\n" +
			"routine logs` lists, it prints the digest of that run.\n\n" +
			"On a terminal the digest has colours and links. Piped or redirected, it is the\n" +
			"Markdown that gofer saved.",
		Example: "  gofer routine show pr-digest\n  gofer routine show pr-digest 20260926T090000Z",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 2 {
				args = args[:1]
			}
			return oneName(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 2 {
				id = args[1]
			}
			rec, digest, err := savedRun(cmd.Context(), args[0], id)
			if err != nil {
				return err
			}
			return a.printRun(cmd.OutOrStdout(), out, rec, digest)
		},
	}
	addOutputFlag(cmd, &out)
	return cmd
}

// savedRun returns the routine's run with the given ID, or its newest run when
// id is empty. The error says what to do when there is none.
func savedRun(ctx context.Context, name, id string) (runs.Record, string, error) {
	store, err := routineEnvFrom(ctx).store()
	if err != nil {
		return runs.Record{}, "", err
	}
	if id != "" {
		rec, digest, err := store.Get(name, id)
		if errors.Is(err, runs.ErrNoRun) {
			err = usageError(fmt.Errorf("%w; list the runs with: gofer routine logs %s -n 0", err, name))
		}
		return rec, digest, err
	}
	rec, digest, err := store.Latest(name)
	if errors.Is(err, runs.ErrNoRuns) {
		err = fmt.Errorf("no runs recorded for %s yet; run it with: gofer routine run %s", name, name)
	}
	return rec, digest, err
}

// firstLine returns the first line of s, shortened for a table cell or a
// notification.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:159]) + "…"
	}
	return s
}
