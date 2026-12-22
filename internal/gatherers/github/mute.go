package github

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/tools/gh"
)

// Muted is the category of items that the digest only counts.
const Muted = "muted"

// NewMute returns the mute of one open pull request. It reads the pull
// request, because CI that is failing already must not end the mute at once.
func NewMute(ctx context.Context, c *gh.Client, repo string, number int, now, until time.Time) (runs.Mute, error) {
	view, err := c.PRView(ctx, repo, number)
	if err != nil {
		return runs.Mute{}, err
	}
	if view.State != "OPEN" {
		return runs.Mute{}, fmt.Errorf("%s#%d is not open, so the digest does not list it", repo, number)
	}
	checks, err := c.PRChecks(ctx, repo, number)
	if err != nil {
		return runs.Mute{}, err
	}
	return runs.Mute{
		URL: view.URL, Repo: repo, Number: number, Title: oneLine(view.Title),
		At: now, Until: until, CIFailing: ciSignal(checks) == "failing",
	}, nil
}

// isMuted reports whether the viewer has muted f and nothing has happened
// since that they asked to hear about: a comment or review by somebody else,
// CI that starts failing, or the end of the time they chose. When the details
// could not be fetched nobody knows, so the pull request is shown.
func (r *run) isMuted(f fetched, info prInfo, viewer string, now time.Time) bool {
	i := slices.IndexFunc(r.mutes, func(m runs.Mute) bool { return m.Is(f.PR.Repo, f.PR.Number) })
	if i < 0 || f.View == nil || f.Error != "" {
		return false
	}
	m := r.mutes[i]
	if !now.Before(m.Until) || info.CI == "failing" && !m.CIFailing {
		return false
	}
	if viewer == "" {
		viewer = f.View.Author
	}
	news := func(by string, at time.Time) bool { return at.After(m.At) && !strings.EqualFold(by, viewer) }
	for _, c := range f.View.Comments {
		if news(c.Author, c.CreatedAt) {
			return false
		}
	}
	for _, rv := range f.View.Reviews {
		if news(rv.Author, rv.SubmittedAt) {
			return false
		}
	}
	return true
}
