package github

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/adk/v2/agent"

	"github.com/TangoEnSkai/gofer/internal/routine"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

// maxFollowed bounds how many pull requests that left the list are looked up,
// and how many issues can be watched.
const maxFollowed = 50

var issueRef = regexp.MustCompile(`^([\w.-]+/[\w.-]+)#([1-9][0-9]{0,8})$`)

// issue is a watched issue, "owner/repo#123" in the spec.
type issue struct {
	repo   string
	number int
}

func (i issue) String() string { return i.repo + "#" + strconv.Itoa(i.number) }

// issuesParam parses the watch_issues list.
func issuesParam(v any) ([]issue, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list such as [owner/repo#123], got %T", paramWatchIssues, v)
	}
	if len(list) > maxFollowed {
		return nil, fmt.Errorf("%s has %d issues, more than %d", paramWatchIssues, len(list), maxFollowed)
	}
	var out []issue
	for _, e := range list {
		s, _ := e.(string)
		m := issueRef.FindStringSubmatch(s)
		if m == nil {
			return nil, fmt.Errorf("%s: %v is not an issue (want owner/repo#123)", paramWatchIssues, e)
		}
		n, _ := strconv.Atoi(m[2]) // at most 9 digits
		if is := (issue{m[1], n}); !slices.Contains(out, is) {
			out = append(out, is)
		}
	}
	return out, nil
}

// follow looks up what the search for open pull requests cannot show: what
// became of the ones that were in the previous run, and the watched issues.
// prs is passed on unchanged. None of this goes to the judge.
func (r *run) follow(ctx agent.Context, prs []gh.PR) ([]gh.PR, error) {
	var (
		done    []entry
		watched []entry
		errs    []routine.ItemError
	)
	open := make(map[string]bool, len(prs))
	for _, pr := range prs {
		open[pr.URL] = true
	}
	looked := 0
	for _, it := range r.previousItems() {
		if !slices.Contains(categories, it.Category) && it.Category != Muted || open[it.URL] || looked == maxFollowed {
			continue
		}
		looked++
		view, err := retry(ctx, r.backoff, func() (*gh.PRDetail, error) { return r.client.PRView(ctx, it.Repo, it.Number) })
		switch {
		case gh.IsFatal(err):
			return nil, err
		case errors.Is(err, gh.ErrExcludedOwner):
			// Its owner has been excluded since then: do not mention it.
		case err != nil:
			errs = append(errs, routine.ItemError{Target: it.URL, Error: "no longer listed as open: " + err.Error()})
		default:
			info := newPRInfo(fetched{PR: gh.PR{URL: it.URL, Repo: it.Repo, Number: it.Number}, View: view}, r.login(), r.now(), r.params.staleAfterDays)
			if e, ok := finished(info, view.State); ok {
				done = append(done, e)
			}
		}
	}
	for _, is := range r.params.watch {
		d, err := retry(ctx, r.backoff, func() (*gh.IssueDetail, error) { return r.client.IssueView(ctx, is.repo, is.number) })
		if gh.IsFatal(err) {
			return nil, err
		}
		if err != nil {
			errs = append(errs, routine.ItemError{Target: is.String(), Error: err.Error()})
			continue
		}
		watched = append(watched, r.watchedEntry(is, d))
	}
	r.mu.Lock()
	r.done, r.watched, r.followErrs = done, watched, errs
	r.mu.Unlock()
	return prs, nil
}

// finished describes a pull request that is not open any more. ok is false
// when it still is.
func finished(pr prInfo, state string) (e entry, ok bool) {
	e = entry{pr: pr, reason: spoke(pr)}
	switch state {
	case "MERGED":
		e.category = merged
	case "CLOSED":
		e.category = closed
	default:
		return entry{}, false
	}
	return e, true
}

// watchedEntry says what is new in an issue since the previous run.
func (r *run) watchedEntry(is issue, d *gh.IssueDetail) entry {
	e := entry{
		pr:       prInfo{URL: d.URL, Repo: is.repo, Number: is.number, Title: oneLine(d.Title)},
		category: watched,
		state:    strings.ToLower(d.State),
	}
	var before *runs.Item
	if it, ok := r.before(d.URL); ok {
		before = &it
	}
	viewer := r.login()
	var facts []string
	if before != nil && before.State != e.state {
		e.news = true
		fact := "it was " + e.state
		if e.state == "open" {
			fact = "it was reopened"
		} else if d.StateReason != "" {
			fact += " as " + strings.ToLower(strings.ReplaceAll(d.StateReason, "_", " "))
		}
		facts = append(facts, fact)
	} else if e.state != "open" {
		facts = append(facts, "it is "+e.state)
	}
	fresh := 0
	if before != nil {
		for _, c := range d.Comments {
			if c.CreatedAt.After(r.previous.StartedAt) && !strings.EqualFold(c.Author, viewer) {
				fresh++
			}
		}
	}
	switch {
	case fresh == 1:
		facts = append(facts, "1 new comment")
	case fresh > 1:
		facts = append(facts, fmt.Sprintf("%d new comments", fresh))
	}
	e.news = e.news || fresh > 0
	if n := len(d.Comments); n > 0 {
		last := d.Comments[n-1]
		by := last.Author
		if strings.EqualFold(by, viewer) {
			by = "you"
		}
		facts = append(facts, fmt.Sprintf("last comment by %s on %s", by, last.CreatedAt.Format(time.DateOnly)))
	}
	if len(facts) == 0 {
		facts = []string{"no comments"}
	}
	e.reason = oneLine(sentence(facts))
	return e
}

// previousItems returns the items of the previous run, if there was one.
func (r *run) previousItems() []runs.Item {
	if r.previous == nil {
		return nil
	}
	return r.previous.Items
}

// before returns what the previous run said about url.
func (r *run) before(url string) (runs.Item, bool) {
	items := r.previousItems()
	i := slices.IndexFunc(items, func(it runs.Item) bool { return it.URL == url })
	if i < 0 {
		return runs.Item{}, false
	}
	return items[i], true
}

func (r *run) login() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.viewer
}
