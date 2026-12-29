package github

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

func TestIsMuted(t *testing.T) {
	muteAt := testNow.Add(-24 * time.Hour)
	view := func(mod func(*gh.PRDetail)) fetched {
		v := &gh.PRDetail{PR: gh.PR{Repo: "octo/a", Number: 1, Author: "me", State: "OPEN"}}
		// All of this was known when it was muted.
		v.Comments = []gh.Comment{{Author: "maintainer", CreatedAt: muteAt.Add(-time.Hour)}}
		if mod != nil {
			mod(v)
		}
		return fetched{PR: gh.PR{Repo: "octo/a", Number: 1}, View: v, Checks: &gh.CheckReport{Buckets: map[string]int{"pass": 1}}}
	}
	failing := &gh.CheckReport{Buckets: map[string]int{"fail": 1}}
	mute := runs.Mute{Repo: "Octo/A", Number: 1, At: muteAt, Until: testNow.Add(time.Hour)}
	later := muteAt.Add(time.Hour)

	for _, tt := range []struct {
		name   string
		f      fetched
		change func(*runs.Mute)
		want   bool
	}{
		{name: "nothing new", f: view(nil), want: true},
		{name: "another pull request", f: view(nil), change: func(m *runs.Mute) { m.Number = 2 }},
		{name: "time is over", f: view(nil), change: func(m *runs.Mute) { m.Until = testNow }},
		{name: "a comment", f: view(func(v *gh.PRDetail) {
			v.Comments = append(v.Comments, gh.Comment{Author: "maintainer", CreatedAt: later})
		})},
		{name: "my own comment", f: view(func(v *gh.PRDetail) {
			v.Comments = append(v.Comments, gh.Comment{Author: "Me", CreatedAt: later})
		}), want: true},
		{name: "a review", f: view(func(v *gh.PRDetail) {
			v.Reviews = []gh.Review{{Author: "maintainer", SubmittedAt: later}}
		})},
		{name: "CI starts failing", f: func() fetched { f := view(nil); f.Checks = failing; return f }()},
		{name: "CI still failing", f: func() fetched { f := view(nil); f.Checks = failing; return f }(),
			change: func(m *runs.Mute) { m.CIFailing = true }, want: true},
		{name: "details missing", f: fetched{PR: gh.PR{Repo: "octo/a", Number: 1}, Error: "HTTP 502"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := mute
			if tt.change != nil {
				tt.change(&m)
			}
			for _, viewer := range []string{"me", ""} { // the login may be unknown
				r := &run{mutes: []runs.Mute{m}}
				if got := r.isMuted(tt.f, newPRInfo(tt.f, viewer, testNow, 14), viewer, testNow); got != tt.want {
					t.Errorf("viewer %q: isMuted = %v, want %v", viewer, got, tt.want)
				}
			}
		})
	}
}

func TestNewMute(t *testing.T) {
	state, checks := "OPEN", `[{"name":"t","state":"FAILURE","bucket":"fail"}]`
	var checksErr error
	c := gh.New(func(_ context.Context, args ...string) ([]byte, error) {
		if args[1] == "checks" {
			return []byte(checks), checksErr
		}
		return fmt.Appendf(nil, `{"number":1,"title":"a\nb","url":"https://github.com/octo/a/pull/1","state":%q,"author":{"login":"me"}}`, state), nil
	})
	until := testNow.AddDate(0, 0, 14)
	m, err := NewMute(context.Background(), c, "octo/a", 1, testNow, until)
	want := runs.Mute{URL: "https://github.com/octo/a/pull/1", Repo: "octo/a", Number: 1, Title: "a b", At: testNow, Until: until, CIFailing: true}
	if err != nil || m != want {
		t.Errorf("NewMute = %+v, %v; want %+v", m, err, want)
	}
	checks, checksErr = "", errBadGateway
	if _, err := NewMute(context.Background(), c, "octo/a", 1, testNow, until); err == nil {
		t.Error("unknown CI was accepted")
	}
	state, checks, checksErr = "MERGED", "[]", nil
	if _, err := NewMute(context.Background(), c, "octo/a", 1, testNow, until); err == nil || !strings.Contains(err.Error(), "is not open") {
		t.Errorf("err = %v, want a refusal of a merged pull request", err)
	}
}

// Whatever group an open pull request was in, the digest reports that it was
// merged.
func TestThenMerged(t *testing.T) {
	for _, before := range []string{Muted, needsReply, waitingOnMaintainer} {
		t.Run(before, func(t *testing.T) { testThenMerged(t, before) })
	}
}

func testThenMerged(t *testing.T, before string) {
	f := newFakeGH(t)
	_, reg, spec := setup(t, f)
	first := signalsRun(t, reg, spec, nil)
	prev := record(first)
	i := slices.IndexFunc(prev.Items, func(it runs.Item) bool {
		return it.Category == waitingOnMaintainer || it.Category == fyi || it.Category == readyToMerge
	})
	if i < 0 {
		t.Fatalf("no quiet pull request in %+v", prev.Items)
	}
	it := prev.Items[i]
	prev.Items[i].Category = before
	key := fmt.Sprintf("%s#%d", it.Repo, it.Number)
	var all []map[string]any
	if err := json.Unmarshal(f.fx.Search, &all); err != nil {
		t.Fatal(err)
	}
	all = slices.DeleteFunc(all, func(pr map[string]any) bool { return pr["url"] == it.URL })
	f.fx.Search, _ = json.Marshal(all)
	var view map[string]any
	if err := json.Unmarshal(f.fx.Views[key], &view); err != nil {
		t.Fatal(err)
	}
	view["state"] = "MERGED"
	f.fx.Views[key], _ = json.Marshal(view)
	if d := signalsRun(t, reg, spec, prev); d.Counts[merged] != 1 {
		t.Errorf("counts = %v, digest:\n%s", d.Counts, d.Markdown)
	}
}

func TestWaitingOnOneLine(t *testing.T) {
	pr := func(repo string, n int, by string) prInfo {
		p := prInfo{URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, n), Repo: repo, Number: n, Title: fmt.Sprintf("title %d", n)}
		if by != "" {
			p.Latest = []activity{{By: by, Kind: "comment", On: "2026-09-25", ByMe: by == "me"}}
		}
		return p
	}
	r := &run{client: gh.New(nil), previous: &runs.Record{Items: []runs.Item{}}}
	var es []entry
	for _, p := range []prInfo{pr("octo/b", 9, ""), pr("octo/a", 12, ""), pr("octo/b", 3, "me"), pr("octo/a", 5, "maintainer"), pr("octo/a", 6, "")} {
		es = append(es, entry{pr: p, reason: "Waiting for a review."})
		if p.Number != 6 {
			r.previous.Items = append(r.previous.Items, runs.Item{URL: p.URL, Category: waitingOnMaintainer})
		}
	}
	d := routine.Digest{Counts: map[string]int{}, Items: []runs.Item{}}
	r.finish(&d, map[string][]entry{waitingOnMaintainer: es}, nil)
	want := `## Waiting on maintainer (5)

- octo/b: [#3](https://github.com/octo/b/pull/3) [#9](https://github.com/octo/b/pull/9)
- octo/a: [#12](https://github.com/octo/a/pull/12)
- [octo/a#5](https://github.com/octo/a/pull/5) title 5
  Waiting for a review.
- [octo/a#6](https://github.com/octo/a/pull/6) title 6 · **new**
  Waiting for a review.
`
	if !strings.Contains(d.Markdown, want) {
		t.Errorf("digest:\n%s\nwant:\n%s", d.Markdown, want)
	}
	if len(d.Items) != 5 || d.Counts[waitingOnMaintainer] != 5 {
		t.Errorf("%d items, counts %v; want all 5", len(d.Items), d.Counts)
	}
}

func TestEverythingMuted(t *testing.T) {
	r := &run{client: gh.New(nil), muted: []prInfo{{URL: "u", Repo: "octo/a", Number: 1}}}
	d := routine.Digest{Counts: map[string]int{}, Items: []runs.Item{}}
	r.finish(&d, map[string][]entry{}, nil)
	if d.Attention || len(d.Items) != 1 || d.Items[0].Category != Muted || !strings.Contains(d.Markdown, "Every open pull request is muted.") {
		t.Errorf("digest = %+v", d)
	}
}
