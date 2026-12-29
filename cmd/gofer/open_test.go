package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/TangoEnSkai/gofer/internal/runs"
)

func TestRoutineOpen(t *testing.T) {
	item := func(n int, cat string) runs.Item {
		return runs.Item{URL: fmt.Sprintf("https://github.com/octo/a/pull/%d", n), Repo: "octo/a", Number: n, Category: cat}
	}
	many := []runs.Item{}
	for n := range 6 {
		many = append(many, item(n+1, "needs_action"))
	}
	bad := item(1, "needs_action")
	bad.URL = "https://evil.example/octo/a/pull/2"
	script := item(1, "needs_action")
	script.URL = "file:///Applications/Calculator.app"

	for _, tt := range []struct {
		name    string
		items   []runs.Item // nil: no run
		args    []string
		answers string // typed on a terminal; "" means there is none
		code    int
		opened  int
		want    string
	}{
		{name: "one", items: []runs.Item{item(1, "needs_action"), item(2, "fyi")}, opened: 1, want: "opened https://github.com/octo/a/pull/1\n"},
		{name: "nothing to do", items: []runs.Item{item(2, "fyi")}, want: "nothing needs your action in the pr-digest digest of "},
		{name: "no run", code: 1, want: "make one with: gofer routine run pr-digest"},
		{name: "many, no terminal", items: many, code: 2, want: "add --yes"},
		{name: "many, --yes", items: many, args: []string{"--yes"}, opened: 6},
		{name: "many, yes", items: many, answers: "maybe\ny\n", opened: 6, want: "Open 6 pull requests in the browser?"},
		{name: "many, no", items: many, answers: "n\n"},
		{name: "many, input ends", items: many, answers: "\x04", code: 1},
		{name: "another address", items: []runs.Item{item(2, "needs_action"), bad}, code: 1, want: "nothing was opened"},
		{name: "a file", items: []runs.Item{script}, code: 1, want: "nothing was opened"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := testApp(t)
			f := newRoutineFakes(t)
			var opened []string
			f.env.browse = func(_ context.Context, urls ...string) error {
				opened = append(opened, urls...)
				return nil
			}
			if tt.items != nil {
				rec := runs.Record{Routine: "pr-digest", StartedAt: testNow, FinishedAt: testNow, Status: runs.StatusOK, Items: tt.items}
				if _, err := f.store.Save(rec, "digest"); err != nil {
					t.Fatal(err)
				}
			}
			if tt.answers != "" {
				a.term = terminal{stdinTTY: true, stdoutTTY: true}
				a.stdin = &typist{lines: strings.SplitAfter(strings.TrimSuffix(tt.answers, "\x04"), "\n")}
			}
			stdout, stderr, code := executeTyping(t, a, f.env, append([]string{"routine", "open", "pr-digest"}, tt.args...)...)
			if code != tt.code || len(opened) != tt.opened || !strings.Contains(stdout+stderr, tt.want) {
				t.Errorf("exit code = %d, opened %q, output %q; want %d, %d pages and %q", code, opened, stdout+stderr, tt.code, tt.opened, tt.want)
			}
		})
	}
}

func TestBrowseRefusesOtherAddresses(t *testing.T) {
	for _, u := range []string{"file:///etc/hosts", "-a", "http://example.com"} {
		if err := browse(context.Background(), u); err == nil {
			t.Errorf("browse(%q) did not fail", u)
		}
	}
}

func TestProgressLine(t *testing.T) {
	a := testApp(t)
	f := newRoutineFakes(t)
	run := func(args ...string) string {
		t.Helper()
		_, stderr, code := executeEnv(t, a, f.env, append([]string{"routine", "run", "pr-digest", "--bundled", "--dry-run"}, args...)...)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, stderr)
		}
		return stderr
	}
	if out := run(); strings.ContainsAny(out, "\r\x1b") {
		t.Errorf("progress in a log: %q", out)
	}
	a.term.stderrTTY = true
	out := run()
	total := strings.Count(searchJSON, `"number"`)
	last := fmt.Sprintf("checked %d of %d pull requests%s", total, total, clearLine)
	if !strings.Contains(out, last) || !strings.Contains(out, "checked 1 of ") {
		t.Errorf("stderr = %q, want progress up to %q", out, last)
	}
	if show, _ := a.progressLine(nil, true); show != nil {
		t.Error("a scheduled run shows progress")
	}
}
