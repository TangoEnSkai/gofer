package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/TangoEnSkai/gofer/internal/config"
	"github.com/TangoEnSkai/gofer/internal/credentials"
	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

const orgsJSON = `[{"login":"octo-corp"},{"login":"secret-corp"},{"login":"golang"}]`

// initFixture is a new user at a terminal: no key, no config, no spec.
type initFixture struct {
	*routineFakes
	a        *app
	mu       sync.Mutex // the gatherer calls gh concurrently
	searches [][]string // gh searches made
	calls    int        // gh commands run
}

func newInitFixture(t *testing.T, answers string) *initFixture {
	t.Helper()
	a := testApp(t)
	a.resolveCredential = func(context.Context) (credentials.Credential, error) {
		return credentials.Credential{}, credentials.ErrNotFound
	}
	a.term = terminal{stdinTTY: true, stdoutTTY: true, stderrTTY: true}
	a.stdin = &typist{lines: strings.SplitAfter(answers, "\n")}
	f := &initFixture{routineFakes: newRoutineFakes(t), a: a}
	answer := f.env.gh
	f.env.gh = func(ctx context.Context, args ...string) ([]byte, error) {
		f.mu.Lock()
		f.calls++
		if args[0] == "search" {
			f.searches = append(f.searches, args)
		}
		f.mu.Unlock()
		if slices.Contains(args, "user/orgs?per_page=100") {
			return []byte(orgsJSON), nil
		}
		return answer(ctx, args...)
	}
	return f
}

// run runs `gofer init` and returns what the user saw on stdout.
func (f *initFixture) run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return executeTyping(t, f.a, f.env, append(args, "init")...)
}

// executeTyping is executeEnv for a command that asks questions. If a's stdin
// is a typist, it answers each one after it has been asked.
func executeTyping(t *testing.T, a *app, env *routineEnv, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	root := newRootCmdFor(a)
	root.SetContext(context.WithValue(context.Background(), routineEnvKey{}, env))
	var out screen
	var errOut strings.Builder
	if p, ok := a.stdin.(*typist); ok {
		p.out = &out
	}
	code = run(root, args, &out, &errOut)
	return out.String(), errOut.String(), code
}

func excludedOwners(t *testing.T) []string {
	t.Helper()
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.ExcludeOwners
}

func TestInit(t *testing.T) {
	f := newInitFixture(t, "2 other-corp\ny\n")
	stdout, stderr, code := f.run(t)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr)
	}
	want := []string{"secret-corp", "other-corp"}
	if got := excludedOwners(t); !slices.Equal(got, want) {
		t.Errorf("exclude_owners = %q, want %q", got, want)
	}
	// Every search, from the very first, leaves the owners out.
	for _, s := range f.searches {
		if !slices.Contains(s, "-org:secret-corp") || !slices.Contains(s, "-org:other-corp") {
			t.Errorf("a search does not exclude both owners: %q", s)
		}
	}
	if len(f.searches) == 0 {
		t.Error("no search was made")
	}
	if !strings.Contains(stdout, "octo/a#1") || !strings.Contains(stdout, "no API key") {
		t.Errorf("no digest in:\n%s", stdout)
	}
	if !f.launchctl.loaded["gui/501/dev.gofer.pr-digest"] {
		t.Errorf("pr-digest was not scheduled:\n%s", stdout)
	}
	if n := len(f.notes.sent()); n != 0 {
		t.Errorf("%d notifications, want none: the user is looking at the digest", n)
	}

	// A second run finds everything in place and asks only about owners.
	f.a.stdin = &typist{lines: []string{"\n"}}
	stdout, stderr, code = f.run(t)
	if code != 0 || !strings.Contains(stdout, "Already excluded: secret-corp, other-corp") || strings.Contains(stdout, "2  secret-corp") ||
		!strings.Contains(stdout, "already scheduled") {
		t.Errorf("second run: exit code = %d, stderr = %q, stdout:\n%s", code, stderr, stdout)
	}
	if got := excludedOwners(t); !slices.Equal(got, want) {
		t.Errorf("second run: exclude_owners = %q, want %q", got, want)
	}
}

// Enter and no: a digest, but no config, spec, or agent.
func TestInitDeclineEverything(t *testing.T) {
	f := newInitFixture(t, "\nmaybe\nn\n")
	stdout, stderr, code := f.run(t)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr)
	}
	for _, want := range []string{"octo/a#1", "Please answer y or n.", "gofer routine add pr-digest --from-bundled", "next on "} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, stdout)
		}
	}
	dir, _ := routine.DefaultDir()
	cfg, _ := config.DefaultPath()
	if fileExists(cfg) || fileExists(filepath.Join(dir, "pr-digest.yaml")) || len(f.launchctl.loaded) != 0 {
		t.Error("init changed something that was declined")
	}
	rec, _, err := f.store.Latest("pr-digest")
	if err != nil || rec.Trigger != runs.TriggerManual {
		t.Errorf("record = %+v, %v; want a manual run, so that `routine show` works", rec, err)
	}
}

func TestInitAsksAgain(t *testing.T) {
	f := newInitFixture(t, "9\nsecret-corp/repo\n@secret-corp, 1\nn\n")
	stdout, _, code := f.run(t)
	if code != 0 {
		t.Fatalf("exit code = %d:\n%s", code, stdout)
	}
	if !strings.Contains(stdout, "there is no number 9 in the list") || !strings.Contains(stdout, `"secret-corp/repo" is not the name`) {
		t.Errorf("output:\n%s", stdout)
	}
	if got, want := excludedOwners(t), []string{"secret-corp", "octo-corp"}; !slices.Equal(got, want) {
		t.Errorf("exclude_owners = %q, want %q", got, want)
	}
}

// Before the owners are chosen, no pull request is queried.
func TestInitStopsAtTheFirstQuestion(t *testing.T) {
	f := newInitFixture(t, "")
	stdout, stderr, code := f.run(t)
	if code != exitFailure || !strings.Contains(stderr, "stopped") {
		t.Errorf("exit code = %d, stderr = %q; want 1", code, stderr)
	}
	if len(f.searches) != 0 {
		t.Errorf("searched before the question was answered: %q\n%s", f.searches, stdout)
	}
}

func TestInitWithoutTerminal(t *testing.T) {
	for name, term := range map[string]terminal{
		"piped input":  {stdinPiped: true, stdoutTTY: true},
		"piped output": {stdinTTY: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInitFixture(t, "")
			f.a.term, f.a.stdin = term, strings.NewReader("1\ny\n")
			_, stderr, code := f.run(t)
			if code != exitUsage || f.calls != 0 {
				t.Errorf("exit code = %d, %d gh commands; want 2 and none", code, f.calls)
			}
			for _, want := range []string{"exclude_owners", "gofer routine run pr-digest --bundled", "gofer routine add pr-digest --from-bundled"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, stderr)
				}
			}
		})
	}
}

func TestInitProblems(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, f *initFixture)
		answer string
		want   string // in stdout or stderr
		code   int
	}{
		"no gh": {func(_ *testing.T, f *initFixture) {
			f.a.ghAuthStatus = func(context.Context) error { return &exec.Error{Name: "gh", Err: exec.ErrNotFound} }
		}, "", "brew install gh && gh auth login", exitFailure},
		"logged out": {func(_ *testing.T, f *initFixture) {
			f.a.ghAuthStatus = func(context.Context) error { return errors.New("exit status 1") }
		}, "", "run: gh auth login", exitFailure},
		"no permission to list organisations": {func(_ *testing.T, f *initFixture) {
			answer := f.env.gh
			f.env.gh = func(ctx context.Context, args ...string) ([]byte, error) {
				if slices.Contains(args, "user/orgs?per_page=100") {
					return nil, &gh.ExitError{Code: 1, Stderr: "HTTP 403: read:org needed"}
				}
				return answer(ctx, args...)
			}
		}, "secret-corp\nn\n", "could not be listed", 0},
		"digest fails": {func(_ *testing.T, f *initFixture) {
			answer := f.env.gh
			f.env.gh = func(ctx context.Context, args ...string) ([]byte, error) {
				if args[0] == "search" {
					return nil, gh.ErrNotAuthenticated
				}
				return answer(ctx, args...)
			}
		}, "\n", "gh is not authenticated", exitFailure},
		"go run": {func(_ *testing.T, f *initFixture) {
			f.env.executable = func() (string, error) { return "", errors.New("gofer is running from a build cache") }
		}, "\n", "This gofer cannot be scheduled", 0},
		"invalid config": {func(t *testing.T, _ *initFixture) {
			path, _ := config.DefaultPath()
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("modle = 1"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "", "unknown key", exitUsage},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInitFixture(t, tc.answer)
			tc.change(t, f)
			stdout, stderr, code := f.run(t)
			if code != tc.code || !strings.Contains(stdout+stderr, tc.want) {
				t.Errorf("exit code = %d, want %d and %q\nstdout: %s\nstderr: %s", code, tc.code, tc.want, stdout, stderr)
			}
			if len(f.launchctl.loaded) != 0 {
				t.Error("something was scheduled")
			}
		})
	}
}

// --config names the file that init writes, also when it does not exist yet.
func TestInitConfigFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gofer.toml")
	f := newInitFixture(t, "1\ny\n")
	if _, stderr, code := f.run(t, "--config", path); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr)
	}
	if cfg, err := config.Load(path); err != nil || !slices.Equal(cfg.ExcludeOwners, []string{"octo-corp"}) {
		t.Errorf("%s: %+v, %v", path, cfg, err)
	}
	plist, err := os.ReadFile(filepath.Join(f.env.launchd.AgentsDir, "dev.gofer.pr-digest.plist"))
	if err != nil || !strings.Contains(string(plist), path) {
		t.Errorf("the scheduled run does not use %s (%v):\n%s", path, err, plist)
	}
}

func TestRoutineRunBundled(t *testing.T) {
	a := testApp(t)
	a.resolveCredential = func(context.Context) (credentials.Credential, error) {
		return credentials.Credential{}, credentials.ErrNotFound
	}
	f := newRoutineFakes(t)
	stdout, stderr, code := executeEnv(t, a, f.env, "routine", "run", "pr-digest", "--bundled")
	if code != 0 || !strings.Contains(stdout, "octo/a#1") {
		t.Errorf("exit code = %d, stderr = %q, stdout:\n%s", code, stderr, stdout)
	}
	if stdout, _, code = executeEnv(t, a, f.env, "routine", "run", "pr-digest", "--bundled", "--dry-run"); code != 0 || !strings.Contains(stdout, "## Judge input") {
		t.Errorf("dry run: exit code = %d:\n%s", code, stdout)
	}
	dir, _ := routine.DefaultDir()
	if fileExists(filepath.Join(dir, "pr-digest.yaml")) || len(f.launchctl.loaded) != 0 {
		t.Error("a trial run wrote a spec or scheduled something")
	}
	for _, args := range [][]string{{"nope", "--bundled"}, {"nope", "--bundled", "--dry-run"}, {"pr-digest", "--bundled", "--scheduled"}} {
		if _, stderr, code := executeEnv(t, a, f.env, append([]string{"routine", "run"}, args...)...); code != exitUsage {
			t.Errorf("%q: exit code = %d, stderr = %q; want 2", args, code, stderr)
		}
	}
	if recs, err := f.store.List("nope", 0); err != nil || len(recs) != 0 {
		t.Errorf("a mistyped name left %d records (%v)", len(recs), err)
	}
}
