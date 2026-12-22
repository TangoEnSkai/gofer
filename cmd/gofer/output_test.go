package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TangoEnSkai/gofer/internal/result"
	"github.com/TangoEnSkai/gofer/internal/runs"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// jsonGolden compares the output of a command with testdata/<name>.golden.json,
// or rewrites that file with -update. If this test fails without a new field,
// programs that read the output break too: see internal/result.
func jsonGolden(t *testing.T, name, got string) {
	t.Helper()
	if !json.Valid([]byte(got)) {
		t.Fatalf("not JSON:\n%s", got)
	}
	path := filepath.Join("testdata", name+".golden.json")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if !bytes.Equal([]byte(got), want) {
		t.Errorf("%s differs from the golden file (run go test -update to accept):\n%s", path, got)
	}
}

func TestJSONOutput(t *testing.T) {
	a, f := noKeyApp(t)
	do := func(want int, args ...string) string {
		t.Helper()
		stdout, stderr, code := executeEnv(t, a, f.env, append(args, "--output", "json")...)
		if code != want {
			t.Fatalf("%q: exit code = %d, want %d; stderr = %q", args, code, want, stderr)
		}
		return stdout
	}

	if got := do(0, "routine", "list"); !strings.Contains(got, `"routines": []`) {
		t.Errorf("empty list = %s", got)
	}
	if got := do(0, "routine", "logs", "pr-digest"); !strings.Contains(got, `"runs": []`) {
		t.Errorf("empty logs = %s", got)
	}

	// The run prints what `show` prints afterwards, also on a terminal.
	ran := do(0, "routine", "run", "pr-digest", "--bundled", "--no-notify")
	if shown := do(0, "routine", "show", "pr-digest"); shown != ran {
		t.Errorf("show printed\n%s\nwant what the run printed:\n%s", shown, ran)
	}

	// The time a run takes differs, so the golden files show a run that is
	// stored with fixed times.
	rec, digest, err := f.store.Latest("pr-digest")
	if err != nil {
		t.Fatal(err)
	}
	rec.StartedAt = testNow.Add(24 * time.Hour)
	rec.FinishedAt = rec.StartedAt.Add(16 * time.Second)
	rec.Trigger, rec.Version = runs.TriggerSchedule, "0.1.0"
	if _, err := f.store.Save(rec, digest); err != nil {
		t.Fatal(err)
	}
	jsonGolden(t, "show", do(0, "routine", "show", "pr-digest"))
	jsonGolden(t, "logs", do(0, "routine", "logs", "pr-digest", "-n", "1"))

	do2 := func(args ...string) {
		t.Helper()
		if _, stderr, code := executeEnv(t, a, f.env, args...); code != 0 {
			t.Fatalf("%q: exit code = %d, stderr = %q", args, code, stderr)
		}
	}
	do2("routine", "add", "pr-digest", "--from-bundled")
	do2("routine", "add", "weekly-review", "--from-bundled")
	do2("routine", "remove", "weekly-review")
	jsonGolden(t, "list", do(0, "routine", "list"))

	config, err := a.configFile()
	if err != nil {
		t.Fatal(err)
	}
	jsonGolden(t, "doctor", strings.ReplaceAll(do(0, "doctor"), config, "/Users/me/.config/gofer/config.toml"))
}

// A program gets a valid answer when something is wrong, too.
func TestJSONOutputFailures(t *testing.T) {
	a, f := noKeyApp(t)
	f.env.gh = fakeGH(errors.New("gh: HTTP 502"))
	stdout, stderr, code := executeEnv(t, a, f.env, "routine", "run", "pr-digest", "--bundled", "--output", "json")
	var d result.Digest
	if err := json.Unmarshal([]byte(stdout), &d); err != nil || code != 1 || stderr == "" {
		t.Fatalf("exit code = %d, stderr = %q, %v:\n%s", code, stderr, err, stdout)
	}
	if d.SchemaVersion != result.SchemaVersion || d.Run.Status != runs.StatusFailed || d.Run.Error == "" || d.Run.Items != nil {
		t.Errorf("result = %+v", d)
	}

	stdout, _, code = executeEnv(t, a, f.env, "doctor", "--output", "json")
	var doc result.Doctor
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || code != 1 || doc.OK {
		t.Fatalf("exit code = %d, %v:\n%s", code, err, stdout)
	}

	for _, args := range [][]string{
		{"routine", "list", "--output", "yaml"},
		{"routine", "show", "pr-digest", "--output", "stream-json"},
		{"routine", "run", "pr-digest", "--bundled", "--dry-run", "--output", "json"},
	} {
		if stdout, _, code := executeEnv(t, a, f.env, args...); code != 2 || stdout != "" {
			t.Errorf("%q: exit code = %d, stdout = %q; want 2 and nothing", args, code, stdout)
		}
	}
}
