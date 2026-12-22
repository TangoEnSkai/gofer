// Package termtext makes text written by a model or by strangers on GitHub
// safe to print on a terminal.
package termtext

import (
	"fmt"
	"strings"
	"unicode"
)

// Clean returns s with every character that could control the terminal or
// reorder the text around it replaced by a visible escape such as \x1b. Only
// newlines and tabs are kept. Without this, "evil #\r\x1b[2K$ ls" in an
// approval prompt would be displayed as "$ ls".
func Clean(s string) string {
	if !strings.ContainsFunc(s, unsafe) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case !unsafe(r):
			b.WriteRune(r)
		case r == '\r':
			b.WriteString(`\r`)
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// unsafe reports control characters (C0, DEL, C1) and the bidirectional
// embeddings, overrides and isolates that can make text read differently
// from what it says (CVE-2021-42574).
func unsafe(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case unicode.IsControl(r):
		return true
	}
	return r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}
