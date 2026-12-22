package github

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

func TestFallbackDigest(t *testing.T) {
	_, reg, spec := setup(t, newFakeGH(t))
	opts := options(false)
	opts.NoModel = "no Gemini API key found"
	res, err := routine.Run(context.Background(), spec, reg, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	d := res.Digest
	n := 0
	for _, c := range d.Counts {
		n += c
	}
	if n != 5 || len(d.ItemErrors) != 1 {
		t.Errorf("Counts = %v, ItemErrors = %v; want all 5 PRs and 1 fetch error", d.Counts, d.ItemErrors)
	}
	if !strings.Contains(d.Markdown, "> **Signals only: no model was used** (no Gemini API key found).") {
		t.Errorf("the digest does not say that no model was used:\n%s", d.Markdown)
	}
	golden(t, "fallback.golden.md", []byte(d.Markdown))
}

// classify follows the order of the judge's instruction: the first category
// that fits wins.
func TestClassify(t *testing.T) {
	healthy := prInfo{CI: "passing", Review: "review_required", Mergeable: "mergeable"}
	with := func(edit func(*prInfo)) prInfo { pr := healthy; edit(&pr); return pr }
	for name, tc := range map[string]struct {
		pr           prInfo
		cat          string
		reason, next string
	}{
		"failing CI": {with(func(p *prInfo) { p.CI = "failing" }), needsAction, "CI is failing.", "Fix the failing checks."},
		"everything wrong": {
			with(func(p *prInfo) {
				p.CI, p.Review, p.Mergeable, p.Inactive, p.StaleLabel, p.Draft = "failing", "changes_requested", "conflicting", true, true, true
			}),
			needsAction, "CI is failing; changes were requested; it conflicts with the base branch.", "Fix the failing checks; address the review; resolve the conflicts.",
		},
		"stale label":      {with(func(p *prInfo) { p.StaleLabel = true }), staleRisk, "It has a stale label.", "Comment or push to keep it open."},
		"inactive":         {with(func(p *prInfo) { p.Inactive, p.DaysSinceActivity = true, 20 }), staleRisk, "No activity for 20 days.", "Ping the reviewers or close it."},
		"approved but old": {with(func(p *prInfo) { p.Review, p.Inactive, p.DaysSinceActivity = "approved", true, 20 }), staleRisk, "No activity for 20 days.", "Ping the reviewers or close it."},
		"ready":            {with(func(p *prInfo) { p.Review = "approved" }), readyToMerge, "Approved, and no check is failing.", "Merge it, or ask a maintainer to."},
		"ready without CI": {with(func(p *prInfo) { p.Review, p.CI = "approved", "none" }), readyToMerge, "Approved, and no check is failing.", "Merge it, or ask a maintainer to."},
		"approved, blocked": {
			with(func(p *prInfo) { p.Review, p.MergeState = "approved", "blocked" }), waitingOnMaintainer,
			"Approved, but GitHub blocks the merge: a required review or check is missing, or only a maintainer may merge.", "Ask a maintainer to merge it.",
		},
		"approved, pending": {with(func(p *prInfo) { p.Review, p.CI = "approved", "pending" }), waitingOnMaintainer, "Waiting for a review or an answer.", ""},
		"approved draft":    {with(func(p *prInfo) { p.Review, p.Draft = "approved", true }), fyi, "Draft.", ""},
		"not fetched":       {with(func(p *prInfo) { p.CI, p.Review, p.Mergeable, p.Error = "unknown", "unknown", "unknown", "HTTP 502" }), fyi, "Its details could not be fetched.", ""},
		"waiting, I spoke last": {
			with(func(p *prInfo) { p.Latest = []activity{{Kind: "comment", By: "me", ByMe: true, On: "2026-09-25"}} }),
			waitingOnMaintainer, "Waiting for a review or an answer.", "",
		},
		"stale, they spoke last": {
			with(func(p *prInfo) {
				p.StaleLabel, p.Latest = true, []activity{{Kind: "comment", By: "octocat", On: "2026-09-25"}}
			}),
			staleRisk, "It has a stale label. Last comment by octocat on 2026-09-25.", "Comment or push to keep it open.",
		},
		"ready, they spoke last": {
			with(func(p *prInfo) {
				p.Review, p.Latest = "approved", []activity{{Kind: "review", By: "octocat", On: "2026-09-25"}}
			}),
			readyToMerge, "Approved, and no check is failing. Last review by octocat on 2026-09-25.", "Merge it, or ask a maintainer to.",
		},
		"waiting, they spoke last": {
			with(func(p *prInfo) {
				p.Latest = []activity{{Kind: "comment", By: "me", ByMe: true, On: "2026-09-24"}, {Kind: "review", By: "octocat", On: "2026-09-25", Text: "could you rename this?"}}
			}),
			needsReply, "Last review by octocat on 2026-09-25.", "Check whether it needs a reply.",
		},
		"cancelled CI": {with(func(p *prInfo) { p.CI = "cancelled" }), needsAction, "A check was cancelled before it had a result.", "Run the cancelled checks again."},
		"waiting, then a command and a bot": {
			with(func(p *prInfo) {
				p.Latest = []activity{
					{Kind: "comment", By: "octocat", On: "2026-09-24", Text: "why?"},
					{Kind: "comment", By: "octocat", On: "2026-09-25", Text: "/review"},
					{Kind: "comment", By: "codecov", On: "2026-09-26", Text: "Coverage 80%"},
				}
			}),
			needsReply, "Last comment by octocat on 2026-09-24.", "Check whether it needs a reply.",
		},
		"I answered, then a command": {
			with(func(p *prInfo) {
				p.Latest = []activity{
					{Kind: "comment", By: "octocat", On: "2026-09-23", Text: "why?"},
					{Kind: "comment", By: "me", ByMe: true, On: "2026-09-24"},
					{Kind: "comment", By: "octocat", On: "2026-09-25", Text: "/review"},
				}
			}),
			waitingOnMaintainer, "Waiting for a review or an answer.", "",
		},
		"a comment that starts with a path": {
			with(func(p *prInfo) {
				p.Latest = []activity{{Kind: "comment", By: "octocat", On: "2026-09-25", Text: "/etc/hosts is wrong here.\nCan you fix it?"}}
			}),
			needsReply, "Last comment by octocat on 2026-09-25.", "Check whether it needs a reply.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			cat, e := classify(tc.pr)
			if cat != tc.cat || e.reason != tc.reason || e.nextAction != tc.next {
				t.Errorf("classify = %s, %q, %q; want %s, %q, %q", cat, e.reason, e.nextAction, tc.cat, tc.reason, tc.next)
			}
			if !reflect.DeepEqual(e.pr, tc.pr) {
				t.Error("classify changed the pull request")
			}
		})
	}
}

func TestSignalsHeadline(t *testing.T) {
	one := []entry{{pr: prInfo{Repo: "octo/a", Number: 1}}}
	two := append(one, entry{pr: prInfo{Repo: "octo/b", Number: 2}})
	for want, groups := range map[string]map[string][]entry{
		"1 PR needs action: octo/a#1":       {needsAction: one, staleRisk: two},
		"2 PRs need action":                 {needsAction: two},
		"2 PRs may need a reply":            {needsReply: two, merged: one},
		"1 PR was merged: octo/a#1":         {merged: one, staleRisk: two},
		"2 PRs were closed without merging": {closed: two, merged: one},
		"1 PR may go stale: octo/a#1":       {staleRisk: one, readyToMerge: two},
		"2 PRs are ready to merge":          {readyToMerge: two, waitingOnMaintainer: one},
		"1 PR is ready to merge: octo/a#1":  {readyToMerge: one},
		"No PR needs action":                {waitingOnMaintainer: two},
	} {
		if got := signalsHeadline(groups); got != want {
			t.Errorf("signalsHeadline = %q, want %q", got, want)
		}
	}
}

// Every open pull request in the run record has the signals it was sorted by.
func TestItemsHaveSignals(t *testing.T) {
	r := &run{client: gh.New(nil), muted: []prInfo{{URL: "m", CI: "failing"}}}
	d := routine.Digest{Counts: map[string]int{}}
	groups := map[string][]entry{}
	for _, cat := range sections {
		groups[cat] = []entry{{pr: prInfo{URL: cat, CI: "passing"}}}
	}
	r.finish(&d, groups, nil)
	for _, it := range d.Items {
		open := it.Category != merged && it.Category != closed && it.Category != watched
		if (it.Signals != nil) != open {
			t.Errorf("%s: signals = %v", it.Category, it.Signals)
		}
	}
	if len(d.Items) != len(sections)+1 {
		t.Errorf("%d items, want %d", len(d.Items), len(sections)+1)
	}
}
