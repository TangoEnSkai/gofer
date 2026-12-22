package termmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const digest = `# My open pull requests · Fri 2026-09-25

**1 PR needs action: octo-org/widgets#42**

> **Signals only: no model was used** (no key).

## Needs action (1)

- [octo-org/widgets#42](https://github.com/octo-org/widgets/pull/42) fix: handle an empty widget list
  CI is failing. Next: Fix the failing checks.

## Waiting on maintainer (2)

- acme/cli: [#7](https://github.com/acme/cli/pull/7) [#8](https://github.com/acme/cli/pull/8)
`

func TestRender(t *testing.T) {
	const (
		bold, dim, reset = "\x1b[1m", "\x1b[2m", "\x1b[0m"
		end              = "\x1b]8;;\x1b\\" + reset
	)
	link := func(url string) string { return "\x1b]8;;" + url + "\x1b\\\x1b[36m" }
	want := bold + "My open pull requests · Fri 2026-09-25" + reset + "\n\n" +
		bold + "1 PR needs action: octo-org/widgets#42" + reset + "\n\n" +
		dim + "│ " + reset + bold + "Signals only: no model was used" + reset + dim + " (no key)." + reset + "\n\n" +
		"\x1b[1;31mNeeds action (1)" + reset + "\n\n" +
		"• " + link("https://github.com/octo-org/widgets/pull/42") + "octo-org/widgets#42" + end + " fix: handle an empty widget list\n" +
		"  CI is failing. Next: Fix the failing checks.\n\n" +
		bold + "Waiting on maintainer (2)" + reset + "\n\n" +
		"• acme/cli: " + link("https://github.com/acme/cli/pull/7") + "#7" + end + " " + link("https://github.com/acme/cli/pull/8") + "#8" + end + "\n"
	got := Render(digest, Options{Headings: map[string]Color{"Needs action": Red}})
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

var (
	sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	osc = regexp.MustCompile(`\x1b\]8;;[^\x1b]*\x1b\\`)
)

func visible(s string) string { return osc.ReplaceAllString(sgr.ReplaceAllString(s, ""), "") }

func TestNoColor(t *testing.T) {
	got := Render(digest, Options{NoColor: true, Headings: map[string]Color{"Needs action": Red}})
	for _, m := range sgr.FindAllString(got, -1) {
		if strings.Contains(m, "3") {
			t.Errorf("colour %q in the output", m)
		}
	}
	if !strings.Contains(got, "\x1b]8;;https://github.com/acme/cli/pull/7") {
		t.Error("NoColor removed the links")
	}
	// Nothing is said by colour alone.
	if a, b := visible(got), visible(Render(digest, Options{})); a != b {
		t.Errorf("the text depends on colour:\n%s\n%s", a, b)
	}
}

func TestWrap(t *testing.T) {
	const url = "https://github.com/octo-org/a-very-long-repository-name/pull/1"
	for name, tc := range map[string]struct {
		in    string
		width int
		want  string
	}{
		"paragraph":   {"one two three four", 9, "one two\nthree\nfour\n"},
		"exact":       {"one two", 7, "one two\n"},
		"item":        {"- one two three", 9, "• one two\n  three\n"},
		"second line": {"  one two three", 9, "  one two\n  three\n"},
		"quote":       {"> one two three", 9, "│ one two\n│ three\n"},
		"heading":     {"## Needs action (2)", 10, "Needs\naction (2)\n"},
		"long word":   {"- see " + url + " now", 20, "• see\n  " + url + "\n  now\n"},
		"Korean":      {"가나다라마바사", 7, "가나다\n라마바\n사\n"},
		"mixed":       {"fix: 한국어 번역 개선", 12, "fix: 한국어\n번역 개선\n"},
		"bold":        {"**one two** three", 9, "one two\nthree\n"},
		"no width":    {"one two three four", 0, "one two three four\n"},
		"tiny":        {"- one two", 1, "• one\n  two\n"},
		"spaces":      {"one  two", 4, "one \ntwo\n"},
		"fence":       {"```\none two\n```", 0, "  one two\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := visible(Render(tc.in, Options{Width: tc.width})); got != tc.want {
				t.Errorf("got\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// Titles are written by strangers.
func TestHostileText(t *testing.T) {
	for _, in := range []string{
		"- [octo-org/api#1](https://evil.example/) t",
		"- [octo-org/api#1](https://evil.example/octo-org/api/pull/1) t",
		"- [octo-org/api#1](https://github.com/octo-org/api/pull/2) t",
		"- [octo-org/api#1](https://github.com.evil.example/octo-org/api/pull/1) t",
		"- [octo-org/api#1](javascript:alert) t",
		"- [octo-org/api#1](https://github.com@evil.example/octo-org/api/pull/1) t",
		"- [evil/x](https://evil.example/octo/x) t",
	} {
		if got := Render(in, Options{}); strings.Contains(got, "\x1b") || !strings.Contains(got, strings.TrimPrefix(in, "- ")) {
			t.Errorf("%q became %q, want the text as it is", in, got)
		}
	}
	got := Render("- \x1b]8;;https://evil.example\x1b\\click\x1b[2J \u202eabc", Options{})
	if strings.ContainsAny(got, "\x1b\u202e") {
		t.Errorf("control characters reach the terminal: %q", got)
	}
}

// Every digest that gofer makes keeps all of its text.
func TestKeepsDigestText(t *testing.T) {
	files, err := filepath.Glob("../gatherers/*/testdata/*.golden.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden digests: %v", err)
	}
	link := regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	words := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, f := range files {
		md, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		plain := link.ReplaceAllString(string(md), "$1")
		plain = regexp.MustCompile(`(?m)^(#+|>|-) |\*\*`).ReplaceAllString(plain, "")
		got := regexp.MustCompile(`[•│]`).ReplaceAllString(visible(Render(string(md), Options{Width: 60})), "")
		if words(got) != words(plain) {
			t.Errorf("%s:\ngot  %s\nwant %s", f, words(got), words(plain))
		}
	}
}
