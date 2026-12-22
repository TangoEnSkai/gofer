package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TangoEnSkai/gofer/internal/runs"
)

// noKeyApp is an app without an API key, so that fixed rules sort the digest.
func noKeyApp(t *testing.T) (*app, *routineFakes) {
	t.Helper()
	f := newInitFixture(t, "")
	return f.a, f.routineFakes
}

func TestMute(t *testing.T) {
	a, f := noKeyApp(t)
	do := func(want int, args ...string) string {
		t.Helper()
		stdout, stderr, code := executeEnv(t, a, f.env, append([]string{"routine"}, args...)...)
		if code != want {
			t.Fatalf("%q: exit code = %d, want %d; stderr = %q", args, code, want, stderr)
		}
		return stdout + stderr
	}
	run := func() (string, runs.Record) {
		t.Helper()
		out := do(0, "run", "pr-digest", "--bundled")
		rec, digest, err := f.store.Latest("pr-digest")
		if err != nil {
			t.Fatal(err)
		}
		return out + digest, rec
	}

	if _, rec := run(); rec.Counts["needs_action"] != 1 || len(f.notes.sent()) != 1 {
		t.Fatalf("counts = %v, %d notifications; want one PR that needs action", rec.Counts, len(f.notes.sent()))
	}
	if out := do(0, "mute", "pr-digest"); !strings.Contains(out, "nothing is muted in pr-digest") {
		t.Errorf("empty list = %q", out)
	}
	out := do(0, "mute", "pr-digest", "https://github.com/octo/a/pull/1/files", "--days", "3")
	until := testNow.AddDate(0, 0, 3).Local().Format("Mon 2006-01-02")
	if !strings.Contains(out, "muted octo/a#1") || !strings.Contains(out, until) {
		t.Errorf("mute = %q", out)
	}
	if out := do(0, "mute", "pr-digest"); !strings.Contains(out, "octo/a#1") || !strings.Contains(out, until) {
		t.Errorf("list = %q", out)
	}

	// Its CI was failing already, so that does not bring it back.
	f.env.now = func() time.Time { return testNow.Add(time.Hour) }
	digest, rec := run()
	if rec.Counts["needs_action"] != 0 || len(f.notes.sent()) != 1 || !strings.Contains(digest, "Muted pull requests: 1.") ||
		strings.Contains(digest, "pull/1)") {
		t.Errorf("counts = %v, %d notifications, digest:\n%s", rec.Counts, len(f.notes.sent()), digest)
	}
	if mutes, _ := f.store.Mutes("pr-digest"); len(mutes) != 1 {
		t.Errorf("mutes = %+v, want the mute kept", mutes)
	}
	if out := do(0, "run", "pr-digest", "--bundled", "--dry-run"); strings.Contains(out, "pull/1\"") {
		t.Errorf("the judge would be told about a muted pull request:\n%s", out)
	}

	// The time is over: it is back, and the mute is forgotten.
	f.env.now = func() time.Time { return testNow.AddDate(0, 0, 3) }
	if digest, rec := run(); rec.Counts["needs_action"] != 1 || !strings.Contains(digest, "was: Muted") || len(f.notes.sent()) != 2 {
		t.Errorf("counts = %v, digest:\n%s", rec.Counts, digest)
	}
	if mutes, _ := f.store.Mutes("pr-digest"); len(mutes) != 0 {
		t.Errorf("mutes = %+v, want none", mutes)
	}

	do(0, "mute", "pr-digest", "OCTO/a#1")
	if out := do(0, "unmute", "pr-digest", "octo/a#1"); !strings.Contains(out, "in the next digest again") {
		t.Errorf("unmute = %q", out)
	}
	if out := do(1, "unmute", "pr-digest", "octo/a#1"); !strings.Contains(out, "is not muted in pr-digest") {
		t.Errorf("second unmute = %q", out)
	}

	for _, args := range [][]string{
		{"mute"}, {"mute", "pr-digest", "octo/a#1", "octo/a#2"}, {"mute", "pr-digest", "octo/a"}, {"mute", "pr-digest", "octo/a#0"},
		{"mute", "pr-digest", "https://github.com/octo/a/issues/1"}, {"mute", "pr-digest", "octo/a#1", "--days", "0"},
		{"mute", "pr-digest", "--days", "3"}, {"mute", "../x", "octo/a#1"}, {"mute", "weekly-review", "octo/a#1"},
		{"mute", "nope", "octo/a#1"}, {"unmute", "pr-digest"},
	} {
		do(2, args...)
	}
}

func TestMuteExcludedOwner(t *testing.T) {
	a, f := noKeyApp(t)
	cfg := writeConfig(t, `exclude_owners = ["octo"]`)
	called := false
	f.env.gh = func(context.Context, ...string) ([]byte, error) {
		called = true
		return nil, errors.New("unexpected")
	}
	if _, _, code := executeEnv(t, a, f.env, "--config", cfg, "routine", "mute", "pr-digest", "octo/a#1"); code == 0 || called {
		t.Errorf("exit code = %d, gh called: %v; want a refusal without a query", code, called)
	}
}

func TestEndMutes(t *testing.T) {
	store := runs.Store{Dir: t.TempDir()}
	mute := func(n int, at time.Time) runs.Mute {
		return runs.Mute{Repo: "octo/a", Number: n, At: at, Until: testNow.AddDate(0, 0, 9)}
	}
	before := testNow.Add(-time.Hour)
	mutes := []runs.Mute{mute(1, before), mute(2, before), mute(3, before), mute(4, testNow.Add(time.Minute)), mute(5, before)}
	if err := store.SetMutes("r", mutes); err != nil {
		t.Fatal(err)
	}
	item := func(n int, cat string) runs.Item {
		return runs.Item{Repo: "octo/a", Number: n, Category: cat, URL: string(rune('0' + n))}
	}
	rec := runs.Record{
		StartedAt:  testNow,
		Status:     runs.StatusPartial,
		Items:      []runs.Item{item(1, "muted"), item(2, "merged"), item(3, "fyi"), item(4, "needs_action")},
		ItemErrors: []runs.ItemError{{Target: "3", Error: "HTTP 502"}},
	}
	failed := rec
	failed.Status = runs.StatusFailed
	for _, tt := range []struct {
		rec  runs.Record
		want []int
	}{
		{failed, []int{1, 2, 3, 4, 5}},
		// 2 was merged. 3 could not be read, 4 was muted during the run, and 5
		// was not listed.
		{rec, []int{1, 3, 4, 5}},
	} {
		if err := endMutes(store, "r", tt.rec); err != nil {
			t.Fatal(err)
		}
		left, err := store.Mutes("r")
		var got []int
		for _, m := range left {
			got = append(got, m.Number)
		}
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("mutes after a %s run = %v, %v; want %v", tt.rec.Status, got, err, tt.want)
		}
	}
}
