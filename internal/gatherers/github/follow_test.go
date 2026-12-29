package github

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

// signalsRun runs the routine without a model after previous.
func signalsRun(t *testing.T, reg *routine.Registry, spec routine.Spec, previous *runs.Record) routine.Digest {
	t.Helper()
	opts := options(false)
	opts.NoModel, opts.Deps.Previous = "no key", previous
	res, err := routine.Run(context.Background(), spec, reg, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res.Digest
}

func record(d routine.Digest) *runs.Record {
	return &runs.Record{Status: runs.StatusOK, StartedAt: testNow.Add(-24 * time.Hour), Items: d.Items}
}

func wantLines(t *testing.T, md string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(md, l) {
			t.Errorf("the digest lacks %q:\n%s", l, md)
		}
	}
}

// Without news the next digest has no marks and only needs attention for what
// is still to do.
func TestUnchangedDigest(t *testing.T) {
	f := newFakeGH(t)
	_, reg, spec := setup(t, f)
	first := signalsRun(t, reg, spec, nil)
	if !first.Attention || len(first.Items) != 5 {
		t.Fatalf("first run: attention %v, items %+v", first.Attention, first.Items)
	}
	second := signalsRun(t, reg, spec, record(first))
	if second.Markdown != first.Markdown || !reflect.DeepEqual(second.Items, first.Items) {
		t.Errorf("an unchanged run differs:\n%s", second.Markdown)
	}
	if !second.Attention {
		t.Error("a pull request still needs action, but the digest does not ask for attention")
	}
}

// A pull request that may go stale asks for attention once, not every day.
func TestStaleNeedsAttentionOnce(t *testing.T) {
	f := newFakeGH(t)
	keep := func(items ...string) {
		var all []map[string]any
		if err := json.Unmarshal(f.fx.Search, &all); err != nil {
			t.Fatal(err)
		}
		all = slices.DeleteFunc(all, func(pr map[string]any) bool {
			return !slices.Contains(items, fmt.Sprintf("%v#%v", pr["repository"].(map[string]any)["nameWithOwner"], pr["number"]))
		})
		f.fx.Search, _ = json.Marshal(all)
	}
	keep("other-org/lib#5", "databricks/cli#100")
	_, reg, spec := setup(t, f)
	first := signalsRun(t, reg, spec, nil)
	if first.Counts[staleRisk] != 1 || !first.Attention {
		t.Fatalf("first run: %v, attention %v", first.Counts, first.Attention)
	}
	if d := signalsRun(t, reg, spec, record(first)); d.Attention {
		t.Error("the same stale pull request asks for attention again")
	}
	before := record(first)
	before.Items = slices.Clone(before.Items)
	for i := range before.Items {
		if before.Items[i].Category == staleRisk {
			before.Items[i].Category = waitingOnMaintainer
		}
	}
	d := signalsRun(t, reg, spec, before)
	if !d.Attention {
		t.Error("a newly stale pull request does not ask for attention")
	}
	wantLines(t, d.Markdown, "perf: cache parsed configs · **was: Waiting on maintainer**")
	before.Items = nil
	before.Items = []runs.Item{}
	wantLines(t, signalsRun(t, reg, spec, before).Markdown, "perf: cache parsed configs · **new**")
}

// A pull request that left the list was merged or closed; the digest says so
// once.
func TestFinishedPullRequests(t *testing.T) {
	f := newFakeGH(t)
	view := func(number int, state string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"number":%d,"title":"t%d","url":"https://github.com/a/b/pull/%d","state":%q,"author":{"login":"octocat"},
			"updatedAt":"2026-09-25T10:00:00Z","comments":[{"author":{"login":"maintainer"},"body":"thanks","createdAt":"2026-09-25T10:00:00Z"}]}`, number, number, number, state))
	}
	f.fx.Views["a/b#1"], f.fx.Views["a/b#2"], f.fx.Views["a/b#3"] = view(1, "MERGED"), view(2, "CLOSED"), view(3, "OPEN")
	_, reg, spec := setup(t, f)
	item := func(repo string, n int, cat string) runs.Item {
		return runs.Item{URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, n), Repo: repo, Number: n, Category: cat}
	}
	before := record(signalsRun(t, reg, spec, nil))
	before.Items = append(slices.Clone(before.Items),
		item("a/b", 1, waitingOnMaintainer), item("a/b", 2, staleRisk), item("a/b", 3, fyi), item("a/b", 4, fyi),
		item("a/b", 5, merged), item("gone-corp/x", 6, fyi))
	c := New(gh.New(f.run).Excluding("gone-corp"))
	c.backoff = 0
	reg = new(routine.Registry)
	if err := reg.Register(c); err != nil {
		t.Fatal(err)
	}

	d := signalsRun(t, reg, spec, before)
	wantLines(t, d.Markdown,
		"## Merged (1)\n\n- [a/b#1](https://github.com/a/b/pull/1) t1\n  Last comment by maintainer on 2026-09-25.\n",
		"## Closed without merging (1)\n\n- [a/b#2](https://github.com/a/b/pull/2) t2\n",
		"- https://github.com/a/b/pull/4: no longer listed as open: ")
	if strings.Contains(d.Markdown, "a/b#3") || strings.Contains(d.Markdown, "gone-corp") {
		t.Errorf("the digest mentions an open or an excluded pull request:\n%s", d.Markdown)
	}
	if n := f.count("view a/b#5"); n != 0 {
		t.Error("a pull request that was already reported as merged was looked up again")
	}
	if d.Counts[merged] != 1 || d.Counts[closed] != 1 {
		t.Errorf("counts = %v", d.Counts)
	}
	again := signalsRun(t, reg, spec, record(d))
	if again.Counts[merged]+again.Counts[closed] != 0 {
		t.Errorf("reported twice:\n%s", again.Markdown)
	}
}

// Search can still list a pull request that has just been merged.
func TestMergedButStillListed(t *testing.T) {
	f := newFakeGH(t)
	f.fx.Views["databricks/cli#100"] = json.RawMessage(strings.Replace(string(f.fx.Views["databricks/cli#100"]), `"OPEN"`, `"MERGED"`, 1))
	if !strings.Contains(string(f.fx.Views["databricks/cli#100"]), "MERGED") {
		t.Fatal("the fixture has no state to change")
	}
	_, reg, spec := setup(t, f)
	d := signalsRun(t, reg, spec, nil)
	if d.Counts[merged] != 1 || d.Counts[readyToMerge] != 0 {
		t.Errorf("counts = %v, want it under merged only", d.Counts)
	}
}

// Merging in one's own repository is not news to oneself.
func TestCompareAttention(t *testing.T) {
	r := &run{viewer: "octocat", previous: &runs.Record{Items: []runs.Item{}}}
	for _, tc := range []struct {
		repo, category string
		news, want     bool
	}{
		{"octocat/a", merged, false, false},
		{"OctoCat/a", closed, false, false},
		{"other/a", merged, false, true},
		{"other/a", closed, false, true},
		{"other/a", needsAction, false, true},
		{"other/a", readyToMerge, false, false},
		{"other/a", watched, true, true},
		{"other/a", watched, false, false},
	} {
		e := entry{pr: prInfo{Repo: tc.repo}, category: tc.category, news: tc.news}
		if got := r.compare(&e); got != tc.want {
			t.Errorf("%+v: attention = %v", tc, got)
		}
	}
}

// A pull request that waits for a reply is news until the viewer has seen it,
// and again when somebody writes something newer.
func TestNeedsReplyAttention(t *testing.T) {
	const url, reason = "https://github.com/other/a/pull/1", "Last review by octocat on 2026-09-25."
	for name, tc := range map[string]struct {
		before runs.Item
		want   bool
	}{
		"newly spoken on": {runs.Item{URL: url, Category: waitingOnMaintainer, Reason: "Waiting for a review or an answer."}, true},
		"seen before":     {runs.Item{URL: url, Category: needsReply, Reason: reason}, false},
		"newer comment":   {runs.Item{URL: url, Category: needsReply, Reason: "Last review by octocat on 2026-09-24."}, true},
	} {
		r := &run{previous: &runs.Record{Items: []runs.Item{tc.before}}}
		e := entry{pr: prInfo{Repo: "other/a", URL: url}, category: needsReply, reason: reason}
		if got := r.compare(&e); got != tc.want {
			t.Errorf("%s: attention = %v, want %v", name, got, tc.want)
		}
	}
}

func TestWatchedIssues(t *testing.T) {
	f := newFakeGH(t)
	comment := func(by, at string) string {
		return fmt.Sprintf(`{"author":{"login":%q},"body":"SECRET-COMMENT","createdAt":%q}`, by, at)
	}
	issue := func(n int, state, reason string, comments ...string) string {
		return fmt.Sprintf(`{"number":%d,"title":"issue %d","url":"https://github.com/a/b/issues/%d","state":%q,"stateReason":%q,"comments":[%s]}`,
			n, n, n, state, reason, strings.Join(comments, ","))
	}
	// The previous run was on 2026-09-25 at 09:00.
	f.issues = map[string]string{
		"a/b#1": issue(1, "OPEN", "", comment("x", "2026-09-20T00:00:00Z"), comment("octocat", "2026-09-25T10:00:00Z")),
		"a/b#2": issue(2, "OPEN", "", comment("x", "2026-09-25T10:00:00Z"), comment("y", "2026-09-26T01:00:00Z")),
		"a/b#3": issue(3, "CLOSED", "NOT_PLANNED"),
	}
	f.fx.Viewer = "octocat"
	_, reg, spec := setup(t, f)
	spec.With[paramWatchIssues] = []any{"a/b#1", "a/b#2", "a/b#3", "a/b#9", "a/b#1"}

	first := signalsRun(t, reg, spec, nil)
	wantLines(t, first.Markdown, "## Watched issues (3)",
		"issue 1\n  Last comment by you on 2026-09-25.",
		"issue 3\n  It is closed.",
		"- a/b#9: gh issue view: ")
	if first.Counts[watched] != 0 {
		t.Errorf("counts = %v; watched issues are not work", first.Counts)
	}

	before := record(first)
	before.Items = slices.Clone(before.Items)
	for i := range before.Items {
		if before.Items[i].Number == 3 {
			before.Items[i].State = "open"
		}
	}
	d := signalsRun(t, reg, spec, before)
	wantLines(t, d.Markdown,
		"issue 1\n  Last comment by you on 2026-09-25.",
		"issue 2\n  2 new comments; last comment by y on 2026-09-26.",
		"issue 3\n  It was closed as not planned.")

	// Issues never reach the judge.
	res, err := routine.Run(context.Background(), spec, reg, nil, options(true))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"SECRET-COMMENT", "issue 2", "a/b"} {
		if strings.Contains(res.Prompt, s) {
			t.Errorf("the judge was sent %q", s)
		}
	}
}

func TestWatchIssuesParam(t *testing.T) {
	got, err := issuesParam([]any{"a/b.c#12", "a/b.c#12", "x-y/z_1#3"})
	if want := []issue{{"a/b.c", 12}, {"x-y/z_1", 3}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("issuesParam = %v, %v; want %v", got, err, want)
	}
	for _, v := range []any{"a/b#1", []any{"a/b"}, []any{"#1"}, []any{"a/b#0"}, []any{12}, []any{"a/b/c#1"}, []any{"a/b#1 --web"}, slices.Repeat([]any{"a/b#1"}, maxFollowed+1)} {
		if _, err := issuesParam(v); err == nil {
			t.Errorf("%v was accepted", v)
		}
	}
}
