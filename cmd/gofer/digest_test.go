package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestPrintDigest(t *testing.T) {
	const md = "# T\n\n## Needs action (1)\n\n- [octo/a#1](https://github.com/octo/a/pull/1) fix\n"
	colour := regexp.MustCompile(`\x1b\[[0-9;]*3[0-9]m`)
	for name, tc := range map[string]struct {
		tty                 bool
		term, noColor       string
		wantMD, wantColours bool
	}{
		"terminal":         {true, "xterm-256color", "", false, true},
		"NO_COLOR":         {true, "xterm-256color", "1", false, false},
		"dumb terminal":    {true, "dumb", "", true, false},
		"pipe, redirected": {false, "xterm-256color", "", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TERM", tc.term)
			t.Setenv("NO_COLOR", tc.noColor)
			a := &app{term: terminal{stdoutTTY: tc.tty}}
			var b strings.Builder
			if err := a.printDigest(&b, md); err != nil {
				t.Fatal(err)
			}
			got := b.String()
			if (got == md) != tc.wantMD || colour.MatchString(got) != tc.wantColours {
				t.Errorf("output = %q", got)
			}
		})
	}
}

// What a script reads from `routine show` is the saved file, byte for byte.
func TestRoutineShowPipedIsMarkdown(t *testing.T) {
	a := testApp(t)
	f := newRoutineFakes(t)
	executeEnv(t, a, f.env, "routine", "run", "pr-digest", "--bundled", "--no-notify")
	_, saved, err := f.store.Latest("pr-digest")
	if err != nil {
		t.Fatal(err)
	}
	if stdout, _, _ := executeEnv(t, a, f.env, "routine", "show", "pr-digest"); stdout != saved {
		t.Errorf("piped output differs from the saved digest:\n%s", stdout)
	}
	a.term.stdoutTTY = true
	if stdout, _, _ := executeEnv(t, a, f.env, "routine", "show", "pr-digest"); stdout == saved {
		t.Error("the digest is not styled on a terminal")
	}
}
