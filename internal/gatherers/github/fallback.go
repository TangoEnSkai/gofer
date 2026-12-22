package github

import (
	"fmt"
	"strings"

	"github.com/TangoEnSkai/gofer/internal/routine"
)

// fallback makes the digest without the model (ADR-0008): classify applies
// the judge's own rules to the signals, as far as signals can decide them.
func (r *run) fallback(reason string) (routine.Digest, error) {
	prs, d, err := r.newDigest()
	if err != nil {
		return routine.Digest{}, err
	}
	groups := map[string][]entry{}
	for _, pr := range prs {
		cat, e := classify(pr)
		groups[cat] = append(groups[cat], e)
	}
	d.Headline = signalsHeadline(groups)
	r.finish(&d, groups, []string{fmt.Sprintf("**Signals only: no model was used** (%s). Fixed rules sorted this list and nobody read the comments, so a question to you can be missed.",
		strings.TrimSuffix(oneLine(reason), "."))})
	return d, nil
}

// classify puts pr in the first category of the judge's instruction that its
// signals decide, with the deciding facts and a next step. It cannot tell
// whether a comment asks for something, so it points out who spoke last.
func classify(pr prInfo) (string, entry) {
	e := entry{pr: pr}
	var facts, steps []string
	add := func(cond bool, fact, step string) {
		if cond {
			facts, steps = append(facts, fact), append(steps, step)
		}
	}
	add(pr.CI == "failing", "CI is failing", "fix the failing checks")
	add(pr.Review == "changes_requested", "changes were requested", "address the review")
	add(pr.Mergeable == "conflicting", "it conflicts with the base branch", "resolve the conflicts")
	if len(facts) > 0 {
		e.reason, e.nextAction = sentence(facts), sentence(steps)
		return needsAction, e
	}

	add(pr.StaleLabel, "it has a stale label", "comment or push to keep it open")
	add(pr.Inactive, fmt.Sprintf("no activity for %d days", pr.DaysSinceActivity), "ping the reviewers or close it")
	if len(facts) > 0 {
		e.reason, e.nextAction = sentence(facts), sentence(steps[:1])
		return staleRisk, e
	}

	switch {
	case pr.Error != "":
		e.reason = "Its details could not be fetched."
		return fyi, e
	case pr.Draft:
		e.reason = "Draft."
		return fyi, e
	case pr.Review == "approved" && (pr.CI == "passing" || pr.CI == "none") && pr.Mergeable != "conflicting":
		e.reason = "Approved, and no check is failing."
		e.nextAction = "Merge it, or ask a maintainer to."
		return readyToMerge, e
	}
	e.reason = "Waiting for a review or an answer."
	if n := len(pr.Latest); n > 0 && !pr.Latest[n-1].ByMe {
		last := pr.Latest[n-1]
		e.reason = fmt.Sprintf("Last %s by %s on %s.", last.Kind, last.By, last.On)
		e.nextAction = "Check whether it needs a reply."
	}
	return waitingOnMaintainer, e
}

// sentence joins parts as one capitalised sentence.
func sentence(parts []string) string {
	s := strings.Join(parts, "; ")
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// signalsHeadline names the most urgent category that has PRs.
func signalsHeadline(groups map[string][]entry) string {
	count := func(cat, one, many string) string {
		if n := len(groups[cat]); n != 1 {
			return fmt.Sprintf("%d PRs %s", n, many)
		}
		pr := groups[cat][0].pr
		return fmt.Sprintf("1 PR %s: %s#%d", one, pr.Repo, pr.Number)
	}
	switch {
	case len(groups[needsAction]) > 0:
		return count(needsAction, "needs action", "need action")
	case len(groups[staleRisk]) > 0:
		return count(staleRisk, "may go stale", "may go stale")
	case len(groups[readyToMerge]) > 0:
		return count(readyToMerge, "is ready to merge", "are ready to merge")
	}
	return "No PR needs action"
}
