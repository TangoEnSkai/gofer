package gh

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const secretOrg = "Secret-Corp"

func TestExcludedSearch(t *testing.T) {
	c, f := newFake([]byte("[]"), nil)
	x := c.Excluding(secretOrg, "octo_emu", "secret-corp")
	if _, err := x.SearchMyOpenPRs(context.Background(), 5); err != nil {
		t.Fatal(err)
	}
	wantArgs(t, f, "search", "prs", "--author=@me", "--state=open", "--sort=updated", "--order=desc",
		"--limit=5", "--json=number,title,url,repository,isDraft,updatedAt",
		"--", "-org:octo_emu", "-org:secret-corp")

	if c.ExcludesOwners() || !x.ExcludesOwners() {
		t.Error("Excluding must return a copy and leave the original client alone")
	}
	if both := x.Excluding("other"); len(both.excluded) != 3 || len(x.excluded) != 2 {
		t.Errorf("excluded = %q and %q, want exclusions to add up in the copy only", both.excluded, x.excluded)
	}
}

// No gh process may start for an excluded owner's repository, whichever
// operation asks and however the owner is written.
func TestExcludedRepoIsRefusedBeforeRunningGH(t *testing.T) {
	f := &fakeGH{respond: func(args []string) ([]byte, error) {
		t.Errorf("gh ran with %q", args)
		return nil, nil
	}}
	c := New(f.run).Excluding(secretOrg)
	ctx := context.Background()

	cases := map[string]func() error{}
	for _, repo := range []string{"Secret-Corp/app", "secret-corp/app", "SECRET-CORP/app"} {
		cases["pr_view "+repo] = func() error { _, err := c.PRView(ctx, repo, 1); return err }
		cases["pr_checks "+repo] = func() error { _, err := c.PRChecks(ctx, repo, 1); return err }
		cases["pr_list "+repo] = func() error { _, err := c.PRList(ctx, repo, "", "", 0); return err }
		cases["issue_view "+repo] = func() error { _, err := c.IssueView(ctx, repo, 1); return err }
		cases["issue_list "+repo] = func() error { _, err := c.IssueList(ctx, repo, "", "", 0); return err }
	}
	for _, path := range []string{
		"repos/secret-corp/app", "/repos/Secret-Corp/app/pulls/1/comments", "repos/secret%2Dcorp/app",
		"repos%2Fsecret-corp%2Fapp", "orgs/secret-corp", "orgs/Secret-Corp/repos?per_page=1", "users/secret-corp",
	} {
		cases["api_get "+path] = func() error { _, err := c.APIGet(ctx, path); return err }
	}
	for name, call := range cases {
		if err := call(); !errors.Is(err, ErrExcludedOwner) || !errors.Is(err, ErrInvalidArgument) || IsFatal(err) {
			t.Errorf("%s: err = %v, want ErrExcludedOwner", name, err)
		}
	}

	// These endpoints do not name an owner, so they could return one.
	for _, path := range []string{
		"search/issues?q=author:me", "user/repos", "user/issues", "user/orgs", "issues", "notifications",
		"repositories/123", "repositories/123/pulls", "organizations/1/repos", "teams/1/repos", "events",
		"users/octocat/repos?type=member", "users/octocat/events", "networks/secret-corp/app/events",
		"repos//secret-corp/app", "repos/./secret-corp/app", "Repos/secret-corp/app", "repos/secret-corp", "gists", "/",
	} {
		if _, err := c.APIGet(ctx, path); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("api_get %s: err = %v, want ErrInvalidArgument", path, err)
		}
	}
}

func TestExclusionLeavesOtherOwnersAlone(t *testing.T) {
	c, _ := newFake([]byte(`{"login":"me"}`), nil)
	c = c.Excluding(secretOrg)
	ctx := context.Background()
	for _, path := range []string{
		"user", "/user", "rate_limit", "users/octocat", "orgs/octo-org/repos", "repos/octo-org/widgets",
		"repos/octo-org/widgets/", "repos/octo-org/widgets/pulls/42/comments?per_page=20",
		"repos/secret-corp-tools/x", "repos/octo-org/secret-corp",
	} {
		if _, err := c.APIGet(ctx, path); err != nil {
			t.Errorf("api_get %s: %v", path, err)
		}
	}
	if _, err := c.PRView(ctx, "secret-corp-tools/x", 1); err != nil {
		t.Errorf("an owner that only starts with an excluded name: %v", err)
	}
}

// A request for an allowed repository can still answer with an excluded
// owner's: GitHub redirects transferred repositories, and forks, timelines
// and parents embed others.
func TestExcludedResponseIsWithheld(t *testing.T) {
	for name, body := range map[string]string{
		"search hit":       `[{"repository":{"nameWithOwner":"Secret-Corp/app"}}]`,
		"redirected PR":    `{"number":1,"url":"https://github.com/secret-corp/app/pull/1"}`,
		"fork's parent":    `{"full_name":"octocat/app","parent":{"full_name":"secret-corp/app"}}`,
		"cross-reference":  `[{"event":"cross-referenced","source":{"issue":{"repository_url":"https://api.github.com/repos/Secret-Corp/app"}}}]`,
		"organisation":     `{"organization":{"url":"https://api.github.com/orgs/secret-corp"}}`,
		"organisation web": `{"html_url":"https://github.com/orgs/secret-corp/projects/1"}`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newFake([]byte(body), nil)
			got, err := c.Excluding(secretOrg).APIGet(context.Background(), "repos/octocat/app")
			if !errors.Is(err, ErrExcludedOwner) || got != nil {
				t.Errorf("APIGet = %q, %v, want nothing and ErrExcludedOwner", got, err)
			}
			if _, err := c.APIGet(context.Background(), "repos/octocat/app"); err != nil {
				t.Errorf("without exclusions: %v", err)
			}
			// gh may print data and still exit non-zero.
			c, _ = newFake([]byte(body), &ExitError{Code: 1})
			if _, err := c.Excluding(secretOrg).PRChecks(context.Background(), "octocat/app", 1); !errors.Is(err, ErrExcludedOwner) {
				t.Errorf("non-zero exit: err = %v, want ErrExcludedOwner", err)
			}
		})
	}
}

// People may mention an excluded owner, link to it, or be the excluded user.
func TestMentionsAreNotWithheld(t *testing.T) {
	body := `[{"url":"https://api.github.com/repos/octocat/app/issues/comments/1",
	  "body":"see https://github.com/secret-corp/app/issues/1 and secret-corp/app",
	  "user":{"login":"secret-corp","url":"https://api.github.com/users/secret-corp","html_url":"https://github.com/secret-corp"},
	  "target_url":"https://ci.example/secret-corp/app"}]`
	c, _ := newFake([]byte(body), nil)
	if _, err := c.Excluding(secretOrg).APIGet(context.Background(), "repos/octocat/app/issues/1/comments"); err != nil {
		t.Error(err)
	}
}

func TestToolReportsExcludedOwner(t *testing.T) {
	c, f := newFake([]byte("[]"), nil)
	c = c.Excluding(secretOrg)
	res, err := c.call(context.Background(), Args{Operation: OpPRList, Repo: "secret-corp/app"})
	if err != nil || res.OK || !strings.Contains(res.Error, "exclude_owners") {
		t.Errorf("result = %+v, %v, want a per-item error naming exclude_owners", res, err)
	}
	if _, err := c.call(context.Background(), Args{Operation: OpSearchMyOpenPRs}); err != nil {
		t.Fatal(err)
	}
	if calls := f.Calls(); len(calls) != 1 || !slices.Contains(calls[0], "-org:secret-corp") {
		t.Errorf("gh calls = %q, want one search that excludes the owner", calls)
	}
}
