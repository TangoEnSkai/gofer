package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/TangoEnSkai/gofer/internal/config"
	"github.com/TangoEnSkai/gofer/internal/credentials"
	"github.com/TangoEnSkai/gofer/internal/launchd"
	"github.com/TangoEnSkai/gofer/internal/result"
	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/spf13/cobra"
)

// keyHint tells the user how to provide an API key.
const keyHint = "set GEMINI_API_KEY, or store it in the Keychain: security add-generic-password -s gofer -a gemini -w"

func newDoctorCmd(a *app) *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check config, credentials, and tools",
		Long: "Doctor reports the config file, effective model, where the API key comes from\n" +
			"(never the key itself), whether the working directory is allowed, and whether\n" +
			"gh is logged in. For scheduled routines it checks that the key is in the\n" +
			"Keychain, that the gofer binary is at a stable path, and that each routine is\n" +
			"loaded in launchd with the settings this version and its spec would give it.\n\n" +
			"Every line starts with ok, warn, or error. Doctor exits non-zero only for an\n" +
			"error: something that stops gofer from doing what is set up. A missing API key is\n" +
			"a warning once a routine is scheduled, because routines deliver without one.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.doctor(cmd.Context(), cmd.OutOrStdout(), out)
		},
	}
	addOutputFlag(cmd, &out)
	return cmd
}

// level says how bad a doctor finding is.
type level string

const (
	levelOK    level = "ok"
	levelWarn  level = "warn"
	levelError level = "error"
)

// report collects doctor's findings. As text it prints one line for each as
// soon as it is known.
type report struct {
	w        io.Writer // nil: print nothing
	findings []result.Finding
	problems []string // the errors, for doctor's own error message
}

func (r *report) row(l level, name, value string) {
	r.line(l, name, value)
	f := result.Finding{Level: string(l), Check: name, Message: value}
	if name == "routine" {
		f.Routine, f.Message, _ = strings.Cut(value, ": ") // see routineState.report
	}
	r.findings = append(r.findings, f)
}

func (r *report) line(l level, name, value string) {
	if r.w != nil {
		fmt.Fprintf(r.w, "%-5s  %-12s %s\n", l, name, value)
	}
}

// fail prints an error row and records problem.
func (r *report) fail(name, value, problem string) {
	r.row(levelError, name, value)
	r.problems = append(r.problems, problem)
}

// more continues the row above.
func (r *report) more(value string) {
	r.line("", "", value)
	r.findings[len(r.findings)-1].Message += "; " + value
}

// doctor writes a setup report to w and returns an error naming any problem
// that stops gofer from doing what is set up.
func (a *app) doctor(ctx context.Context, w io.Writer, out format) error {
	r := &report{w: w}
	if out.json() {
		r.w = nil
	}
	env := routineEnvFrom(ctx)

	cfg, err := a.loadConfig()
	if err != nil {
		r.fail("config", err.Error(), "invalid config")
		cfg = a.override(config.Default())
	} else if path, _ := a.configFile(); fileExists(path) { // loadConfig already resolved path
		r.row(levelOK, "config", path)
	} else {
		r.row(levelOK, "config", path+" (not found; using defaults)")
	}

	model := cfg.Model
	if a.model != "" {
		model += " (--model)"
	}
	r.row(levelOK, "model", model)

	// What is scheduled decides how bad a missing key or gh is.
	routines, routinesErr := inspectRoutines(ctx, env.launchd)
	scheduled := slices.ContainsFunc(routines, routineState.scheduled)

	var source string
	switch cred, err := a.resolveCredential(ctx); {
	case err == nil:
		r.row(levelOK, "credentials", cred.Source)
		source = cred.Source
	case scheduled:
		r.row(levelWarn, "credentials", "none: "+err.Error()+"; routines work without one, chat and gofer -p do not")
		r.more(keyHint)
	default:
		r.fail("credentials", "none: "+err.Error(), err.Error())
		r.more(keyHint)
	}

	// launchd jobs do not see the shell's GEMINI_API_KEY.
	inKeychain := source == credentials.SourceKeychain
	if !inKeychain {
		_, err := env.keychain(ctx)
		inKeychain = err == nil
	}
	if inKeychain {
		r.row(levelOK, "keychain", "key found (scheduled routines read it)")
	} else {
		r.row(levelWarn, "keychain", fmt.Sprintf("no key; scheduled routines deliver signals-only digests; store one with: security add-generic-password -s %s -a %s -w",
			credentials.KeychainService, credentials.KeychainAccount))
	}

	if err := checkWorkdir(cfg); err != nil {
		r.row(levelWarn, "workdir", err.Error())
	} else {
		r.row(levelOK, "workdir", "allowed")
	}

	if len(cfg.ExcludeOwners) > 0 {
		r.row(levelOK, "excluded", strings.Join(cfg.ExcludeOwners, ", ")+" (GitHub owners gofer never queries)")
	} else {
		r.row(levelOK, "excluded", "no GitHub owners (set exclude_owners in the config file)")
	}

	if err := a.ghAuthStatus(ctx); err == nil {
		r.row(levelOK, "gh", "logged in")
	} else {
		value := "`gh auth status` failed; run it for details, or `gh auth login`"
		if errors.Is(err, exec.ErrNotFound) {
			value = "not installed (brew install gh)"
		}
		if scheduled {
			r.fail("gh", value, "scheduled routines need gh, and it is not ready")
		} else {
			r.row(levelWarn, "gh", value)
		}
	}

	switch exe, err := env.executable(); {
	case err != nil:
		r.row(levelWarn, "binary", err.Error())
	case launchd.VersionedPath(exe):
		r.row(levelWarn, "binary", exe+" (a versioned path the next upgrade removes; run gofer from the package manager's symlink, e.g. /opt/homebrew/bin/gofer)")
	default:
		r.row(levelOK, "binary", exe)
	}

	switch {
	case routinesErr != nil:
		r.row(levelWarn, "routines", routinesErr.Error())
	case len(routines) == 0:
		r.row(levelOK, "routines", "none")
	}
	for _, rt := range routines {
		rt.report(r)
	}

	if out.json() {
		if err := result.Write(w, result.Doctor{Header: result.NewHeader(), OK: len(r.problems) == 0, Findings: r.findings}); err != nil {
			return err
		}
	}
	if len(r.problems) > 0 {
		return fmt.Errorf("doctor: %s", strings.Join(r.problems, "; "))
	}
	return nil
}

// routineState is what doctor finds out about one routine.
type routineState struct {
	name      string
	status    launchd.Status
	statusErr error
	specErr   error // the spec is missing or invalid
	outdated  bool  // the agent is not what `routine add` would install now
	agentErr  error // the agent's plist could not be compared
}

func (s routineState) scheduled() bool { return s.status.Installed || s.status.Loaded }

// inspectRoutines looks at every routine that has a spec or an agent.
func inspectRoutines(ctx context.Context, m launchd.Manager) ([]routineState, error) {
	names, err := routineNames(m)
	if err != nil {
		return nil, err
	}
	dir, err := routine.DefaultDir()
	if err != nil {
		return nil, err
	}
	out := make([]routineState, len(names))
	for i, name := range names {
		s := routineState{name: name}
		s.status, s.statusErr = m.Status(ctx, name)
		var spec routine.Spec
		if spec, s.specErr = routine.Load(dir, name); s.specErr == nil && s.status.Installed {
			s.outdated, s.agentErr = agentOutdated(m, spec)
		}
		out[i] = s
	}
	return out, nil
}

// agentOutdated reports whether spec's installed agent differs from the one
// this version of gofer would install: after an upgrade that changed the
// agent, or after the spec's schedule was edited. The binary, the config file,
// and the directories that the agent was installed with are taken as intended.
func agentOutdated(m launchd.Manager, spec routine.Spec) (bool, error) {
	in, err := m.ReadInstalled(spec.Name)
	if err != nil {
		return false, err
	}
	schedule, err := launchd.ParseSchedule(spec.Schedule)
	if err != nil {
		return false, err
	}
	job := launchd.Job{
		Name:       spec.Name,
		Executable: in.ProgramArguments[0],
		Args:       jobArgs(installedConfig(in.ProgramArguments), spec.Name),
		Schedule:   schedule,
		LogPath:    in.LogPath,
		Env:        map[string]string{},
	}
	for _, k := range xdgVars {
		if v, ok := in.Env[k]; ok {
			job.Env[k] = v
		}
	}
	same, err := in.Matches(job)
	return !same, err
}

// installedConfig returns the --config path in an agent's arguments, or "".
func installedConfig(args []string) string {
	if i := slices.Index(args, "--config"); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func (s routineState) report(r *report) {
	add := "gofer routine add " + s.name
	state := func(text string) string { return s.name + ": " + text }
	switch {
	case s.statusErr != nil:
		r.row(levelWarn, "routine", state(firstLine(s.statusErr.Error())))
	case s.scheduled() && errors.Is(s.specErr, fs.ErrNotExist):
		r.fail("routine", state("scheduled, but it has no spec; remove it with: gofer routine remove "+s.name), "routine "+s.name+" has no spec")
	case s.specErr != nil:
		r.fail("routine", state(s.specErr.Error()), "routine "+s.name+" has an invalid spec")
	case s.status.Installed && !s.status.Loaded:
		r.fail("routine", state("installed, not loaded, so it does not run; load it with: "+add), "routine "+s.name+" is not loaded")
	case !s.status.Loaded:
		r.row(levelOK, "routine", state("not scheduled"))
	case s.agentErr != nil:
		r.row(levelWarn, "routine", state("loaded, but its agent could not be checked ("+firstLine(s.agentErr.Error())+"); install it again with: "+add))
	case s.outdated:
		r.row(levelWarn, "routine", state("loaded, but with older settings than this gofer or its spec has; update it with: "+add))
	case s.status.LastExitCode != nil && *s.status.LastExitCode != 0:
		r.row(levelWarn, "routine", state(fmt.Sprintf("loaded, last exit %d; see: gofer routine logs %s", *s.status.LastExitCode, s.name)))
	default:
		r.row(levelOK, "routine", state(describeStatus(s.status)))
	}
}

// routineNames returns, sorted, the routines that have a spec in the routines
// directory or an agent plist in m's LaunchAgents directory.
func routineNames(m launchd.Manager) ([]string, error) {
	specDir, err := routine.DefaultDir()
	if err != nil {
		return nil, err
	}
	agentDir := m.AgentsDir
	if agentDir == "" {
		if agentDir, err = launchd.DefaultAgentsDir(); err != nil {
			return nil, err
		}
	}
	var names []string
	for _, g := range []struct{ dir, prefix, suffix string }{
		{specDir, "", ".yaml"},
		{agentDir, launchd.LabelPrefix, ".plist"},
	} {
		// Glob only fails on a malformed pattern; a missing dir matches nothing.
		paths, _ := filepath.Glob(filepath.Join(g.dir, g.prefix+"*"+g.suffix))
		for _, p := range paths {
			name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), g.prefix), g.suffix)
			if routine.ValidateName(name) == nil {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
