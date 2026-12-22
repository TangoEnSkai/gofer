package gh

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// ErrExcludedOwner means a query was refused, or its response withheld,
// because it concerns a repository of an excluded owner (ADR-0009). It is an
// ErrInvalidArgument, so callers do not retry it.
var ErrExcludedOwner = fmt.Errorf("%w: the repository's owner is excluded (exclude_owners in config.toml)", ErrInvalidArgument)

// Excluding returns a copy of c that also excludes owners (organisations or
// users, compared without regard to case):
//
//   - searches carry the exclusion in the query, so GitHub leaves those
//     owners' items out;
//   - a query for one of their repositories is refused before gh runs;
//   - APIGet only accepts endpoints whose path names the owner, because
//     others (search, notifications, repositories/ID, ...) span owners;
//   - a response that still contains one of their repositories, for example
//     through a transferred repository, is withheld.
func (c *Client) Excluding(owners ...string) *Client {
	cp := *c
	cp.excluded = slices.Clone(c.excluded)
	for _, o := range owners {
		cp.excluded = append(cp.excluded, strings.ToLower(o))
	}
	slices.Sort(cp.excluded)
	cp.excluded = slices.Compact(cp.excluded)
	return &cp
}

// ExcludesOwners reports whether any owner is excluded.
func (c *Client) ExcludesOwners() bool { return len(c.excluded) > 0 }

func (c *Client) isExcluded(owner string) bool {
	return slices.Contains(c.excluded, strings.ToLower(owner))
}

// searchExclusions returns the arguments that end a gh search command: "--",
// so that gh does not read a leading "-" as a flag, and one -org: qualifier
// per excluded owner. GitHub applies -org: to users as well.
func (c *Client) searchExclusions() []string {
	if !c.ExcludesOwners() {
		return nil
	}
	args := []string{"--"}
	for _, o := range c.excluded {
		args = append(args, "-org:"+o)
	}
	return args
}

// checkRepo validates repo and refuses an excluded owner's.
func (c *Client) checkRepo(repo string) error {
	if err := checkRepo(repo); err != nil {
		return err
	}
	if owner, _, _ := strings.Cut(repo, "/"); c.isExcluded(owner) {
		return ErrExcludedOwner
	}
	return nil
}

// checkAPIPath validates p. When owners are excluded it also requires an
// endpoint that is about one named, allowed owner or about the viewer alone.
func (c *Client) checkAPIPath(p string) error {
	if err := checkAPIPath(p); err != nil {
		return err
	}
	if !c.ExcludesOwners() {
		return nil
	}
	u, err := url.Parse(p) // checkAPIPath already parsed it
	if err != nil {
		return invalid("path %q: %v", p, err)
	}
	// u.Path is decoded, so an escaped owner is compared as GitHub reads it.
	segs := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if slices.Contains(segs[:len(segs)-1], "") || slices.Contains(segs, ".") {
		return invalid("path %q must not contain empty or . segments", p)
	}
	switch {
	case len(segs) == 1 && (segs[0] == "user" || segs[0] == "rate_limit"):
		return nil
	case len(segs) == 2 && segs[0] == "users",
		len(segs) >= 2 && segs[0] == "orgs",
		len(segs) >= 3 && segs[0] == "repos":
		if c.isExcluded(segs[1]) {
			return ErrExcludedOwner
		}
		return nil
	}
	return invalid("path %q may return repositories of excluded owners; use repos/OWNER/REPO/..., orgs/ORG/... or users/LOGIN", p)
}

// checkResponse withholds gh output that contains a repository of an
// excluded owner. Output that is not JSON is left to the caller.
func (c *Client) checkResponse(out []byte) error {
	if !c.ExcludesOwners() {
		return nil
	}
	var v any
	if json.Unmarshal(out, &v) != nil {
		return nil
	}
	if c.containsExcluded(v) {
		return fmt.Errorf("%w; the response contained it and was withheld", ErrExcludedOwner)
	}
	return nil
}

// containsExcluded looks for an excluded owner's repository in the fields
// GitHub itself fills in (repository names and links). Text written by
// people is not searched: mentioning an owner is not their data.
func (c *Client) containsExcluded(v any) bool {
	switch x := v.(type) {
	case []any:
		return slices.ContainsFunc(x, c.containsExcluded)
	case map[string]any:
		for k, val := range x {
			s, ok := val.(string)
			if !ok {
				if c.containsExcluded(val) {
					return true
				}
				continue
			}
			switch {
			case k == "full_name" || k == "nameWithOwner":
				owner, _, _ := strings.Cut(s, "/")
				ok = c.isExcluded(owner)
			case k == "url" || strings.HasSuffix(k, "_url"):
				ok = c.isExcluded(linkOwner(s))
			default:
				ok = false
			}
			if ok {
				return true
			}
		}
	}
	return false
}

// linkOwner returns the owner of the repository or organisation a GitHub web
// or API link points into, or "". A user's profile link names no repository,
// so an excluded user's comments elsewhere stay readable.
func linkOwner(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 2 {
		return ""
	}
	switch strings.ToLower(u.Host) {
	case "api.github.com":
		if segs[0] == "repos" || segs[0] == "orgs" {
			return segs[1]
		}
	case "github.com":
		if segs[0] == "orgs" {
			return segs[1]
		}
		return segs[0]
	}
	return ""
}
