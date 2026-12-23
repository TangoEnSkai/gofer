package github

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/TangoEnSkai/gofer/internal/llmtest"
	"github.com/TangoEnSkai/gofer/internal/routine"
)

// privateText is everything the fixture says about octo-org/widgets#42 that
// must not reach the model when that repository is private.
var privateText = []string{"octo-org", "widgets", "handle empty", "bug", "Ready for review", "Buy now", "add a test for the empty case"}

const publicAnswer = `{"items":[
	{"url":"https://github.com/octocat/gadgets/pull/7","category":"waiting_on_maintainer","reason":"Judged.","next_action":""},
	{"url":"https://github.com/octo-org/widgets/pull/42","category":"fyi","reason":"Guessed by the judge.","next_action":""}
],"headline":"Nothing urgent"}`

// The judge does not learn that a private repository's pull request exists
// (ADR-0010); the digest still has it, sorted by the fixed rules.
func TestPrivateReposAreWithheld(t *testing.T) {
	f := newFakeGH(t)
	f.private = []string{"octo-org/widgets#42"}
	_, reg, spec := setup(t, f)
	m := llmtest.New(llmtest.Text(publicAnswer))
	res, err := routine.Run(context.Background(), spec, reg, m, options(false))
	if err != nil {
		t.Fatal(err)
	}
	sent := res.Prompt + llmtest.Transcript(m.Requests()[0])
	for _, s := range privateText {
		if strings.Contains(sent, s) {
			t.Errorf("the model was sent %q", s)
		}
	}
	if !strings.Contains(sent, "octocat/gadgets") {
		t.Error("the model was not sent the public pull requests")
	}
	md := res.Digest.Markdown
	for _, want := range []string{
		"[octo-org/widgets#42](https://github.com/octo-org/widgets/pull/42) fix: handle empty widget list",
		"Pull requests in private repositories: 1.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the digest lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "Guessed by the judge") {
		t.Error("the judge's answer about a withheld pull request was used")
	}
	// It needs action, which the judge cannot know.
	if res.Digest.Counts[needsAction] != 1 || res.Digest.Headline != "1 PR needs action: octo-org/widgets#42" {
		t.Errorf("counts = %v, headline = %q", res.Digest.Counts, res.Digest.Headline)
	}
}

// When gofer cannot tell which repositories are public, it treats all of them
// as private.
func TestUnknownVisibilityWithholdsAll(t *testing.T) {
	f := newFakeGH(t)
	f.fail("search public", slices.Repeat([]error{errBadGateway}, attempts)...)
	_, reg, spec := setup(t, f)
	m := llmtest.New(llmtest.Text(`{"items":[],"headline":"No open pull requests"}`))
	res, err := routine.Run(context.Background(), spec, reg, m, options(false))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(promptData(t, res.Prompt)); got != "[]" {
		t.Errorf("the model was sent %s", got)
	}
	if md := res.Digest.Markdown; !strings.Contains(md, "could not find out which repositories are public") || strings.Contains(md, "No open pull requests") {
		t.Errorf("digest:\n%s", md)
	}
}

func TestSendPrivate(t *testing.T) {
	f := newFakeGH(t)
	f.private = []string{"octo-org/widgets#42"}
	_, reg, spec := setup(t, f)
	spec.With[paramSendPrivate] = true
	res, err := routine.Run(context.Background(), spec, reg, nil, options(true))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Prompt, "octo-org/widgets") {
		t.Error("send_private: true did not send the private repository")
	}
	if n := f.count("search public"); n != 0 {
		t.Errorf("asked for the public repositories %d times, want 0", n)
	}
	for _, v := range []any{"yes", 1, nil} {
		if _, err := parseParams(map[string]any{paramSendPrivate: v}); err == nil {
			t.Errorf("send_private: %v was accepted", v)
		}
	}
}
