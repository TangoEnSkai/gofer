package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TangoEnSkai/gofer/internal/llmtest"
	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

// weekPR is a pull request that fakeSearch knows. Times are hours before
// testNow; 0 means not closed.
type weekPR struct {
	repo            string
	number          int
	title, state    string
	created, closed int
	private         bool
}

var weekPRs = []weekPR{
	{"octo-org/widgets", 42, "fix: handle empty widget list", "merged", 72, 24, false},
	{"octo-org/widgets", 41, "feat: add <pr_data> export", "merged", 30, 20, false},
	{"Databricks/cli", 100, "docs: clarify bundle deploy flags", "merged", 24 * 40, 100, false},
	{"octocat/secret", 3, "feat: the hidden plan", "merged", 50, 1, true},
	{"other-org/lib", 5, "perf: cache parsed configs", "closed", 24 * 20, 48, false},
	{"octo-org/api", 7, "feat: paginate", "open", 10, 0, false},
	{"octo-org/api", 9, "feat: filter", "open", 9, 0, false},
	{"octocat/secret", 4, "feat: the other plan", "open", 8, 0, true},
	{"old-org/old", 3, "fix: closed, then reopened", "open", 24 * 60, 24, false},
	{"old-org/old", 1, "fix: long ago", "merged", 24 * 60, 24 * 30, false},
	{"old-org/old", 2, "fix: still waiting", "open", 24 * 60, 0, false},
}

// fakeSearch answers `gh search prs` by applying the filters to weekPRs, as
// GitHub would. fail, if set, can fail a call first.
type fakeSearch struct {
	t     *testing.T
	fail  func(args []string) error
	calls [][]string
}

func (f *fakeSearch) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if f.fail != nil {
		if err := f.fail(args); err != nil {
			return nil, err
		}
	}
	if !slices.Equal(args[:3], []string{"search", "prs", "--author=@me"}) {
		f.t.Errorf("unexpected gh call %q", args)
	}
	at := func(hours int) time.Time { return testNow.Add(-time.Duration(hours) * time.Hour) }
	out := []map[string]any{}
	for _, pr := range weekPRs {
		keep := true
		for _, a := range args[3:] {
			flag, v, _ := strings.Cut(a, "=")
			since := func() time.Time {
				ts, err := time.Parse(time.RFC3339, strings.TrimPrefix(v, ">="))
				if err != nil {
					f.t.Errorf("%s: %v", a, err)
				}
				return ts
			}
			switch flag {
			case "--created":
				keep = keep && !at(pr.created).Before(since())
			case "--closed":
				keep = keep && pr.closed != 0 && !at(pr.closed).Before(since())
			case "--merged-at":
				keep = keep && pr.state == "merged" && !at(pr.closed).Before(since())
			case "--repo":
				keep = keep && pr.repo == v
			case "--visibility":
				keep = keep && !pr.private
			case "--sort", "--order", "--limit", "--json", "--":
			default:
				owner, ok := strings.CutPrefix(a, "-org:")
				if !ok {
					f.t.Errorf("unexpected argument %q", a)
				}
				keep = keep && !strings.EqualFold(owner, strings.Split(pr.repo, "/")[0])
			}
		}
		if !keep {
			continue
		}
		item := map[string]any{
			"number": pr.number, "title": pr.title, "state": pr.state, "author": map[string]string{"login": "octocat"},
			"url":        fmt.Sprintf("https://github.com/%s/pull/%d", pr.repo, pr.number),
			"repository": map[string]string{"nameWithOwner": pr.repo},
			"createdAt":  at(pr.created), "closedAt": time.Time{}, "updatedAt": at(pr.closed),
		}
		if pr.closed != 0 {
			item["closedAt"] = at(pr.closed)
		}
		out = append(out, item)
	}
	return json.Marshal(out)
}

func weekSetup(t *testing.T, f *fakeSearch, with string, excluded ...string) (*routine.Registry, routine.Spec) {
	t.Helper()
	g := NewWeek(gh.New(f.run).Excluding(excluded...))
	g.backoff = 0
	var reg routine.Registry
	if err := reg.Register(g); err != nil {
		t.Fatal(err)
	}
	spec, err := routine.Parse([]byte("name: weekly-review\ngatherer: github.my_week\nschedule: \"0 17 * * 5\"\nwith: " + with + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return &reg, spec
}

func TestWeekJudged(t *testing.T) {
	f := &fakeSearch{t: t}
	reg, spec := weekSetup(t, f, `{merged_targets: [{merged: 10, since: 2026-09-20}, {merged: 2, since: "2026-08-01", repo: old-org/old}]}`)
	m := llmtest.New(llmtest.Text(`{"summary":"You fixed widgets\nand documented the CLI. Pagination is still open."}`))
	res, err := routine.Run(context.Background(), spec, reg, m, options(false))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "week.golden.md", []byte(res.Digest.Markdown))
	if want := "4 PRs merged, 6 opened, 1 closed without merging"; res.Digest.Headline != want {
		t.Errorf("headline = %q, want %q", res.Digest.Headline, want)
	}
	if c := res.Digest.Counts; c[merged] != 4 || c[closed] != 1 || c[opened] != 6 {
		t.Errorf("counts = %v", c)
	}
	if len(res.Digest.Items) != 8 || !res.Digest.Attention {
		t.Errorf("%d items, attention %v; want 8 and true", len(res.Digest.Items), res.Digest.Attention)
	}

	// Titles are data, and private repositories are not mentioned (ADR-0010).
	if strings.Contains(res.Prompt, "secret") || strings.Contains(res.Prompt, "plan") {
		t.Errorf("the prompt names a private repository:\n%s", res.Prompt)
	}
	if n := strings.Count(res.Prompt, "<pr_data>"); n != 1 {
		t.Errorf("the prompt has %d <pr_data> tags, want 1: a title could close the block", n)
	}
	var in map[string][]map[string]any
	if err := json.Unmarshal(promptData(t, res.Prompt), &in); err != nil {
		t.Fatal(err)
	}
	if len(in["merged"]) != 3 || len(in["closed_without_merging"]) != 1 || len(in["opened_and_still_open"]) != 2 {
		t.Errorf("judge input = %v", in)
	}
}

func TestWeekFallback(t *testing.T) {
	f := &fakeSearch{t: t}
	reg, spec := weekSetup(t, f, "{}", "octo-org")
	opts := options(false)
	opts.NoModel = "no Gemini API key found"
	res, err := routine.Run(context.Background(), spec, reg, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "week_fallback.golden.md", []byte(res.Digest.Markdown))
	for _, c := range f.calls {
		if !slices.Contains(c, "-org:octo-org") {
			t.Errorf("a search does not exclude the owner: %q", c)
		}
	}
	if strings.Contains(res.Digest.Markdown, "octo-org") {
		t.Errorf("the digest names an excluded owner:\n%s", res.Digest.Markdown)
	}
}

func TestWeekSendPrivate(t *testing.T) {
	f := &fakeSearch{t: t}
	reg, spec := weekSetup(t, f, "{send_private: true}")
	res, err := routine.Run(context.Background(), spec, reg, nil, options(true))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Prompt, "the hidden plan") || len(f.calls) != 2 {
		t.Errorf("%d searches, prompt:\n%s", len(f.calls), res.Prompt)
	}
}

func TestWeekProblems(t *testing.T) {
	run := func(t *testing.T, f *fakeSearch, with string) (routine.Result, error) {
		reg, spec := weekSetup(t, f, with, "hidden-org")
		m := llmtest.New(llmtest.Text(`{"summary":"A summary of nothing."}`))
		return routine.Run(context.Background(), spec, reg, m, options(false))
	}
	failing := func(flag string, err error) func([]string) error {
		return func(args []string) error {
			if slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, flag) }) {
				return err
			}
			return nil
		}
	}

	t.Run("list fails", func(t *testing.T) {
		if _, err := run(t, &fakeSearch{t: t, fail: failing("--created", errBadGateway)}, "{}"); err == nil || !strings.Contains(err.Error(), "list my new PRs") {
			t.Errorf("err = %v, want a failed run", err)
		}
	})
	t.Run("gh logged out", func(t *testing.T) {
		if _, err := run(t, &fakeSearch{t: t, fail: failing("--visibility", gh.ErrNotAuthenticated)}, "{}"); !errors.Is(err, gh.ErrNotAuthenticated) {
			t.Errorf("err = %v, want ErrNotAuthenticated", err)
		}
	})
	t.Run("visibility unknown", func(t *testing.T) {
		res, err := run(t, &fakeSearch{t: t, fail: failing("--visibility", errBadGateway)}, "{}")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(res.Prompt, "octo-org") || strings.Contains(res.Digest.Markdown, "A summary of nothing") ||
			!strings.Contains(res.Digest.Markdown, "the model was told about none of them") {
			t.Errorf("prompt:\n%s\ndigest:\n%s", res.Prompt, res.Digest.Markdown)
		}
	})
	t.Run("target fails", func(t *testing.T) {
		res, err := run(t, &fakeSearch{t: t, fail: failing("--merged-at", errBadGateway)},
			"{merged_targets: [{merged: 1, since: 2026-09-01}, {merged: 1, since: 2026-09-01, repo: hidden-org/x}]}")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Digest.ItemErrors) != 2 || strings.Contains(res.Digest.Markdown, "hidden-org") || strings.Contains(res.Digest.Markdown, "## Targets") {
			t.Errorf("item errors = %v, digest:\n%s", res.Digest.ItemErrors, res.Digest.Markdown)
		}
	})
}

func TestWeekQuiet(t *testing.T) {
	saved := weekPRs
	weekPRs = nil
	defer func() { weekPRs = saved }()
	reg, spec := weekSetup(t, &fakeSearch{t: t}, "{}")
	opts := options(false)
	opts.NoModel = "no key"
	res, err := routine.Run(context.Background(), spec, reg, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if d := res.Digest; d.Headline != "No pull requests merged, opened or closed" || d.Attention || d.Items == nil || strings.Contains(d.Markdown, "##") {
		t.Errorf("digest = %+v", d)
	}
}

func TestWeekValidate(t *testing.T) {
	g := NewWeek(nil)
	date := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	good := []map[string]any{
		nil,
		{"days": 14, "send_private": true},
		{"merged_targets": []any{map[string]any{"merged": 10, "since": date, "repo": "a/b"}}},
		{"merged_targets": []any{map[string]any{"merged": 10, "since": "2026-12-22"}}},
	}
	for _, with := range good {
		if err := g.Validate(with); err != nil {
			t.Errorf("Validate(%v): %v", with, err)
		}
	}
	target := func(m map[string]any) map[string]any { return map[string]any{"merged_targets": []any{m}} }
	for want, with := range map[string]map[string]any{
		"days must be between": {"days": 0},
		"send_private must be": {"send_private": "yes"},
		"unknown parameter":    {"limit": 5},
		"must be a list":       {"merged_targets": 10},
		"merged must be":       target(map[string]any{"merged": 0, "since": date}),
		"since must be a date": target(map[string]any{"merged": 1, "since": "yesterday"}),
		"repo must be":         target(map[string]any{"merged": 1, "since": date, "repo": "a"}),
		"unknown key":          target(map[string]any{"merged": 1, "since": date, "owner": "a"}),
		"needs merged and":     target(map[string]any{"merged": 1}),
		"must be like":         {"merged_targets": []any{"10"}},
		"more than 10":         {"merged_targets": make([]any, 11)},
	} {
		if err := g.Validate(with); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Validate(%v) = %v, want %q", with, err, want)
		}
	}
}

func TestRoughly(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                 "0 minutes",
		time.Minute:       "1 minute",
		119 * time.Minute: "119 minutes",
		47 * time.Hour:    "47 hours",
		60 * time.Hour:    "3 days",
	} {
		if got := roughly(d); got != want {
			t.Errorf("roughly(%s) = %q, want %q", d, got, want)
		}
	}
}
