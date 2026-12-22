package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TangoEnSkai/gofer/internal/credentials"
	"github.com/TangoEnSkai/gofer/internal/routine"
)

func TestDoctorOK(t *testing.T) {
	a := testApp(t)
	stdout, stderr, code := runDoctor(t, a)
	if code != 0 || stderr != "" {
		t.Fatalf("exit code = %d, stderr = %q; want 0 and empty", code, stderr)
	}
	wantPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "gofer", "config.toml")
	assertRows(t, stdout,
		"ok     config       "+wantPath+" (not found; using defaults)",
		"ok     model        gemini-flash-latest",
		"ok     credentials  env:GEMINI_API_KEY",
		"ok     keychain     key found",
		"ok     workdir      allowed",
		"ok     excluded     no GitHub owners",
		"ok     gh           logged in",
		"ok     binary       "+homebrewGofer,
		"ok     routines     none",
	)
}

// runDoctor runs `gofer [args] doctor` with every routine effect faked:
// the Keychain has the key, no routines, and a stable binary.
func runDoctor(t *testing.T, a *app, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return executeEnv(t, a, newRoutineFakes(t).env, append(args, "doctor")...)
}

func TestDoctorRoutines(t *testing.T) {
	a := testApp(t)
	f := newRoutineFakes(t)
	if _, stderr, code := executeEnv(t, a, f.env, "routine", "add", "pr-digest", "--from-bundled"); code != 0 {
		t.Fatalf("add: %s", stderr)
	}
	stdout, stderr, code := executeEnv(t, a, f.env, "doctor")
	if code != 0 || stderr != "" {
		t.Errorf("exit code = %d, stderr = %q; want 0 and empty", code, stderr)
	}
	assertRows(t, stdout, "ok     routine      pr-digest: loaded, last exit 0")

	// Scheduled routines cannot read GEMINI_API_KEY from the shell, but they
	// still run without a key (ADR-0008), so that is not a problem.
	noKey := func(context.Context) (credentials.Credential, error) {
		return credentials.Credential{}, credentials.ErrNotFound
	}
	f.env.keychain, a.resolveCredential = noKey, noKey
	stdout, stderr, code = executeEnv(t, a, f.env, "doctor")
	if code != 0 {
		t.Errorf("no key: exit code = %d, stderr = %q; want 0", code, stderr)
	}
	assertRows(t, stdout,
		"warn   credentials  none: no Gemini API key found; routines work without one",
		keyHint,
		"warn   keychain     no key; scheduled routines deliver signals-only digests; store one with: security add-generic-password -s gofer -a gemini -w")

	// Without gh a scheduled routine has nothing to report.
	a.ghAuthStatus = func(context.Context) error { return errors.New("exit status 1") }
	stdout, stderr, code = executeEnv(t, a, f.env, "doctor")
	if code != 1 || !strings.Contains(stderr, "scheduled routines need gh") {
		t.Errorf("no gh: exit code = %d, stderr = %q; want 1", code, stderr)
	}
	assertRows(t, stdout, "error  gh           `gh auth status` failed")
}

func TestDoctorRoutineProblems(t *testing.T) {
	const old = "<string>--scheduled</string>"
	for name, tc := range map[string]struct {
		change func(t *testing.T, f *routineFakes, spec, plist string)
		want   string
		code   int
	}{
		"not scheduled": {func(t *testing.T, f *routineFakes, _, plist string) {
			remove(t, plist)
			clear(f.launchctl.loaded)
		}, "ok     routine      pr-digest: not scheduled", 0},
		"not loaded": {func(_ *testing.T, f *routineFakes, _, _ string) {
			clear(f.launchctl.loaded)
		}, "error  routine      pr-digest: installed, not loaded, so it does not run; load it with: gofer routine add pr-digest", 1},
		"no spec": {func(t *testing.T, _ *routineFakes, spec, _ string) {
			remove(t, spec)
		}, "error  routine      pr-digest: scheduled, but it has no spec; remove it with: gofer routine remove pr-digest", 1},
		"invalid spec": {func(t *testing.T, _ *routineFakes, spec, _ string) {
			replaceIn(t, spec, "schedule:", "shedule:")
		}, "error  routine      pr-digest: ", 1},
		"agent of an older gofer": {func(t *testing.T, _ *routineFakes, _, plist string) {
			replaceIn(t, plist, old, "")
		}, "warn   routine      pr-digest: loaded, but with older settings than this gofer or its spec has; update it with: gofer routine add pr-digest", 0},
		"new schedule": {func(t *testing.T, _ *routineFakes, spec, _ string) {
			replaceIn(t, spec, "0 9 * * 1-5", "30 8 * * 1-5")
		}, "warn   routine      pr-digest: loaded, but with older settings", 0},
		"unreadable agent": {func(t *testing.T, _ *routineFakes, _, plist string) {
			if err := os.WriteFile(plist, []byte("bplist00"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "warn   routine      pr-digest: loaded, but its agent could not be checked", 0},
		"other binary": {func(t *testing.T, _ *routineFakes, _, plist string) {
			replaceIn(t, plist, homebrewGofer, "/Users/me/go/bin/gofer")
		}, "ok     routine      pr-digest: loaded", 0},
	} {
		t.Run(name, func(t *testing.T) {
			a := testApp(t)
			f := newRoutineFakes(t)
			if _, stderr, code := executeEnv(t, a, f.env, "routine", "add", "pr-digest", "--from-bundled"); code != 0 {
				t.Fatalf("add: %s", stderr)
			}
			dir, err := routine.DefaultDir()
			if err != nil {
				t.Fatal(err)
			}
			plist, err := f.env.launchd.PlistPath("pr-digest")
			if err != nil {
				t.Fatal(err)
			}
			tc.change(t, f, filepath.Join(dir, "pr-digest.yaml"), plist)
			stdout, stderr, code := executeEnv(t, a, f.env, "doctor")
			if code != tc.code {
				t.Errorf("exit code = %d, stderr = %q; want %d", code, stderr, tc.code)
			}
			assertRows(t, stdout, tc.want)
		})
	}
}

// An agent installed with --config and moved directories is not outdated.
func TestDoctorRoutineWithConfig(t *testing.T) {
	cfg := writeConfig(t, `model = "gemini-2.5-pro"`)
	a := testApp(t)
	f := newRoutineFakes(t)
	if _, stderr, code := executeEnv(t, a, f.env, "--config", cfg, "routine", "add", "pr-digest", "--from-bundled"); code != 0 {
		t.Fatalf("add: %s", stderr)
	}
	stdout, _, _ := executeEnv(t, a, f.env, "doctor")
	assertRows(t, stdout, "ok     routine      pr-digest: loaded, last exit 0")
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// replaceIn replaces the one occurrence of old in the file at path.
func replaceIn(t *testing.T, path, old, new string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), old); n != 1 {
		t.Fatalf("%s contains %q %d times, want once", path, old, n)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorKeychainSource(t *testing.T) {
	a := testApp(t)
	f := newRoutineFakes(t)
	a.resolveCredential = func(context.Context) (credentials.Credential, error) {
		return credentials.Credential{Key: secret, Source: credentials.SourceKeychain}, nil
	}
	f.env.keychain = func(context.Context) (credentials.Credential, error) {
		t.Error("doctor read the Keychain twice")
		return credentials.Credential{}, credentials.ErrNotFound
	}
	stdout, _, _ := executeEnv(t, a, f.env, "doctor")
	assertRows(t, stdout, "ok     credentials  keychain", "ok     keychain     key found")
}

func TestDoctorBinary(t *testing.T) {
	tests := map[string]struct {
		path string
		err  error
		want string
	}{
		"cellar":   {path: "/opt/homebrew/Cellar/gofer/0.1.0/bin/gofer", want: "warn   binary       /opt/homebrew/Cellar/gofer/0.1.0/bin/gofer (a versioned path"},
		"go run":   {err: errors.New("launchd: gofer is running from /tmp/go-build1/exe/gofer, a Go build cache"), want: "warn   binary       launchd: gofer is running from /tmp/go-build1"},
		"homebrew": {path: homebrewGofer, want: "ok     binary       " + homebrewGofer},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			a := testApp(t)
			f := newRoutineFakes(t)
			f.env.executable = func() (string, error) { return tt.path, tt.err }
			stdout, _, code := executeEnv(t, a, f.env, "doctor")
			if code != 0 {
				t.Errorf("exit code = %d, want 0 (an unstable binary is a warning)", code)
			}
			assertRows(t, stdout, tt.want)
		})
	}
}

func TestDoctorConfigAndModelOverride(t *testing.T) {
	cfg := writeConfig(t, "model = \"gemini-2.5-flash-lite\"\nexclude_owners = [\"Secret-Corp\", \"other\"]")

	stdout, _, code := runDoctor(t, testApp(t), "--config", cfg)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	assertRows(t, stdout, "ok     config       "+cfg, "ok     model        gemini-2.5-flash-lite",
		"ok     excluded     Secret-Corp, other (GitHub owners gofer never queries)")

	stdout, _, _ = runDoctor(t, testApp(t), "--config", cfg, "--model", "gemini-2.5-pro")
	assertRows(t, stdout, "ok     model        gemini-2.5-pro (--model)")
}

func TestDoctorNoKey(t *testing.T) {
	a := testApp(t)
	// The real resolver with an empty environment and an empty Keychain item.
	a.resolveCredential = credentials.Resolver{
		Getenv: func(string) string { return "" },
		Run:    func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	}.Resolve

	stdout, stderr, code := runDoctor(t, a)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	assertRows(t, stdout, "error  credentials  none: no Gemini API key found", keyHint)
	if want := "gofer: doctor: no Gemini API key found\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestDoctorInvalidConfig(t *testing.T) {
	cfg := writeConfig(t, "[limits]\nrequests_per_minute = -1")
	stdout, stderr, code := runDoctor(t, testApp(t), "--config", cfg)
	if code != 1 || !strings.Contains(stderr, "invalid config") {
		t.Errorf("exit code = %d, stderr = %q; want 1 and invalid config", code, stderr)
	}
	assertRows(t, stdout, "error  config       config "+cfg, "ok     model        gemini-flash-latest")
}

func TestDoctorDeniedWorkdir(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cfg := writeConfig(t, "deny_dirs = ["+quote(dir)+"]")

	stdout, _, code := runDoctor(t, testApp(t), "--config", cfg)
	if code != 0 {
		t.Errorf("exit code = %d, want 0 (a denied workdir is reported, not fatal)", code)
	}
	assertRows(t, stdout, "warn   workdir      refusing to run in ")
}

func TestDoctorGh(t *testing.T) {
	tests := map[string]struct {
		err  error
		want string
	}{
		"not installed": {&exec.Error{Name: "gh", Err: exec.ErrNotFound}, "warn   gh           not installed"},
		"logged out":    {errors.New("exit status 1"), "warn   gh           `gh auth status` failed"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			a := testApp(t)
			a.ghAuthStatus = func(context.Context) error { return tt.err }
			stdout, _, code := runDoctor(t, a)
			if code != 0 {
				t.Errorf("exit code = %d, want 0 (gh is optional)", code)
			}
			assertRows(t, stdout, tt.want)
		})
	}
}

// assertRows checks that each want is the start of some line of out.
func assertRows(t *testing.T, out string, want ...string) {
	t.Helper()
	lines := strings.Split(out, "\n")
next:
	for _, w := range want {
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), strings.TrimSpace(w)) {
				continue next
			}
		}
		t.Errorf("output has no line starting with %q:\n%s", w, out)
	}
}
