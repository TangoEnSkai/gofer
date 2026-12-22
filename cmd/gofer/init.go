package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/TangoEnSkai/gofer/internal/config"
	"github.com/TangoEnSkai/gofer/internal/launchd"
	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/termtext"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

// initRoutine is the routine that `gofer init` shows and schedules.
const initRoutine = "pr-digest"

func newInitCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Set gofer up: choose owners, see a first digest, schedule it",
		Long: "Init asks which GitHub organisations gofer must never query, before it looks at\n" +
			"any pull request, and saves the answer in the config file. It then shows a first\n" +
			"digest and offers to schedule it. Nothing is scheduled unless you say yes, and\n" +
			"you can run init again at any time.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.init(cmd)
		},
	}
}

// errInputEnded means that the user ended the input instead of answering.
var errInputEnded = errors.New("stopped: the input ended before the question was answered")

func (a *app) init(cmd *cobra.Command) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	env := routineEnvFrom(ctx)
	path, err := a.configFile()
	if err != nil {
		return err
	}
	if !a.term.stdinTTY || !a.term.stdoutTTY {
		return usageError(fmt.Errorf("init asks questions, so it needs a terminal; nothing was changed. Without one:\n"+
			"  1. to keep gofer away from an organisation, put this in %s: exclude_owners = [\"example-corp\"]\n"+
			"  2. see a digest:  gofer routine run %s --bundled\n"+
			"  3. schedule it:   gofer routine add %s --from-bundled", path, initRoutine, initRoutine))
	}
	cfg, err := config.Load(path)
	if err != nil {
		return usageError(err)
	}
	if err := a.ghAuthStatus(ctx); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("gofer reads GitHub through gh, which is not installed; run: brew install gh && gh auth login")
		}
		return fmt.Errorf("gofer reads GitHub through gh, which is not logged in; run: gh auth login")
	}
	in := newLineReader(a.stdin)

	fmt.Fprint(out, "Step 1 of 3: whose repositories should gofer never query?\n\n")
	owners, err := askOwners(ctx, in, out, env, cfg)
	if err != nil {
		return err
	}
	if len(owners) > 0 {
		if err := config.AddExcludedOwners(path, owners...); err != nil {
			return err
		}
		fmt.Fprintf(out, "Saved in %s\n", path)
	}
	// Read the file again: the digest must see what was just excluded.
	if cfg, err = a.loadConfig(); err != nil {
		return usageError(err)
	}
	if len(cfg.ExcludeOwners) > 0 {
		fmt.Fprintf(out, "gofer never queries: %s\n", strings.Join(cfg.ExcludeOwners, ", "))
	} else {
		fmt.Fprintln(out, "gofer may query every repository that gh can read.")
	}

	fmt.Fprintf(out, "\nStep 2 of 3: your first digest\n\n")
	spec, err := findSpec(initRoutine, false)
	bundled := errors.Is(err, fs.ErrNotExist)
	if bundled {
		spec, err = findSpec(initRoutine, true)
	}
	if err != nil {
		return err
	}
	if cred, err := a.resolveCredential(ctx); err == nil {
		fmt.Fprintf(out, "Reading your open pull requests. Gemini judges them, with the key from %s.\n\n", cred.Source)
	} else {
		fmt.Fprint(out, "Reading your open pull requests. There is no API key, so fixed rules sort them.\n\n")
	}
	if err := a.routineRun(cmd, initRoutine, runOptions{noNotify: true, bundled: bundled}); err != nil {
		return err
	}

	fmt.Fprint(out, "\nStep 3 of 3: get it without asking\n\n")
	return a.offerSchedule(cmd, env, in, spec, bundled)
}

// askOwners asks which owners to exclude and returns the new ones.
func askOwners(ctx context.Context, in *lineReader, out io.Writer, env routineEnv, cfg config.Config) ([]string, error) {
	excluded := func(owner string) bool {
		return slices.ContainsFunc(cfg.ExcludeOwners, func(o string) bool { return strings.EqualFold(o, owner) })
	}
	if len(cfg.ExcludeOwners) > 0 {
		fmt.Fprintf(out, "Already excluded: %s\n", strings.Join(cfg.ExcludeOwners, ", "))
	}
	orgs, err := viewerOrgs(ctx, gh.New(env.gh))
	if err != nil {
		if gh.IsFatal(err) {
			return nil, err
		}
		fmt.Fprintf(out, "Your organisations could not be listed (%s).\n", termtext.Clean(firstLine(err.Error())))
	}
	orgs = slices.DeleteFunc(orgs, excluded)
	if len(orgs) > 0 {
		fmt.Fprintln(out, "Your GitHub account belongs to:")
		for i, o := range orgs {
			fmt.Fprintf(out, "  %2d  %s\n", i+1, o)
		}
		fmt.Fprintln(out, "Type the numbers to exclude, or any other names, separated by spaces.")
	} else {
		fmt.Fprintln(out, "Type names of organisations or users, separated by spaces.")
	}
	fmt.Fprintln(out, "Press Enter to exclude nothing more.")
	for {
		answer, err := askLine(ctx, in, out)
		if err != nil {
			return nil, err
		}
		owners, err := parseOwners(answer, orgs)
		if err == nil {
			return owners, nil
		}
		fmt.Fprintf(out, "%v. Please try again.\n", err)
	}
}

// parseOwners turns "1, 3 other-corp" into owner names. Numbers count from 1
// in orgs.
func parseOwners(answer string, orgs []string) ([]string, error) {
	var owners []string
	for _, f := range strings.FieldsFunc(answer, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
		name := strings.TrimPrefix(f, "@")
		if n, err := strconv.Atoi(name); err == nil {
			if n < 1 || n > len(orgs) {
				return nil, fmt.Errorf("there is no number %d in the list", n)
			}
			name = orgs[n-1]
		}
		if !config.ValidOwner(name) {
			return nil, fmt.Errorf("%q is not the name of an organisation or user", termtext.Clean(f))
		}
		if !slices.Contains(owners, name) {
			owners = append(owners, name)
		}
	}
	return owners, nil
}

// viewerOrgs returns the names of the organisations gh's user belongs to. It
// reads the memberships only, not a repository, so c needs no exclusions.
func viewerOrgs(ctx context.Context, c *gh.Client) ([]string, error) {
	raw, err := c.APIGet(ctx, "user/orgs?per_page=100")
	if err != nil {
		return nil, err
	}
	var orgs []struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(raw, &orgs); err != nil {
		return nil, fmt.Errorf("gh api user/orgs: unexpected output: %w", err)
	}
	var names []string
	for _, o := range orgs {
		if config.ValidOwner(o.Login) {
			names = append(names, o.Login)
		}
	}
	return names, nil
}

// offerSchedule asks whether to schedule spec and does so on a yes.
func (a *app) offerSchedule(cmd *cobra.Command, env routineEnv, in *lineReader, spec routine.Spec, bundled bool) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	if st, err := env.launchd.Status(ctx, spec.Name); err == nil && st.Loaded {
		fmt.Fprintf(out, "%s is already scheduled (%s). Check the setup with: gofer doctor\n", spec.Name, spec.Schedule)
		return nil
	}
	add := "gofer routine add " + spec.Name
	if bundled {
		add += " --from-bundled"
	}
	if _, err := env.executable(); err != nil {
		fmt.Fprintf(out, "This gofer cannot be scheduled: %v\nThen schedule the digest with: %s\n", err, add)
		return nil
	}
	schedule, err := launchd.ParseSchedule(spec.Schedule)
	if err != nil {
		return fmt.Errorf("routine %s: %w", spec.Name, err)
	}
	next := ""
	now := env.now().Local()
	if times := launchd.Times(schedule, now, now.AddDate(1, 0, 1)); len(times) > 0 {
		next = ", next on " + times[0].Format("Mon 2006-01-02 at 15:04")
	}
	fmt.Fprintf(out, "launchd can run it on schedule %q%s, and post a notification when\nsomething needs you. Schedule it? [y]es / [n]o\n", spec.Schedule, next)
	yes, err := askYesNo(ctx, in, out)
	if err != nil {
		return err
	}
	if !yes {
		fmt.Fprintf(out, "Not scheduled. You can do it later with: %s\n", add)
		return nil
	}
	if err := a.routineAdd(cmd, spec.Name, bundled, false); err != nil {
		return err
	}
	fmt.Fprintln(out, "Done. Change the time in the spec file and run the same command again: gofer routine add "+spec.Name)
	return nil
}

// askYesNo reads the answer to a question that has just been printed.
func askYesNo(ctx context.Context, in *lineReader, out io.Writer) (bool, error) {
	for {
		answer, err := askLine(ctx, in, out)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		fmt.Fprintln(out, "Please answer y or n.")
	}
}

// askLine prints a prompt and returns the next line. What was typed before the
// prompt does not count, as in the REPL.
func askLine(ctx context.Context, in *lineReader, out io.Writer) (string, error) {
	if _, open := in.discard(); !open {
		return "", errInputEnded
	}
	fmt.Fprint(out, "> ")
	select {
	case line, open := <-in.lines:
		if !open {
			fmt.Fprintln(out)
			return "", errInputEnded
		}
		return line, nil
	case <-ctx.Done():
		fmt.Fprintln(out)
		return "", ctx.Err()
	}
}
