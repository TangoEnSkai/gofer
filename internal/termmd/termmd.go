// Package termmd shows the Markdown of a digest on a terminal: headings in
// bold or colour, links that can be clicked, and text wrapped to the window.
//
// It knows the Markdown that gofer's own digests use, not all of Markdown.
// Anything else is printed as it is, so no text gets lost.
package termmd

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"

	"github.com/TangoEnSkai/gofer/internal/termtext"
)

// Color is an ANSI foreground colour. The terminal's theme decides how it
// looks.
type Color int

// Colors a heading can have.
const (
	NoColor Color = 0
	Red     Color = 31
	Green   Color = 32
	Yellow  Color = 33
	Blue    Color = 34
	Magenta Color = 35
	Cyan    Color = 36
)

// Options say what the terminal can show.
type Options struct {
	// Width is the number of columns to wrap at; 0 does not wrap.
	Width int
	// NoColor leaves colours out. Bold, dim and links stay.
	NoColor bool
	// Headings gives second-level headings a colour, by their text without a
	// count: "Stale risk" for "## Stale risk (3)".
	Headings map[string]Color
}

// Render returns md for a terminal. Text in it may come from strangers, so
// control characters are shown as escapes, and a link is only made when its
// text names its target.
func Render(md string, o Options) string {
	r := renderer{o: o}
	for line := range strings.SplitSeq(strings.TrimSuffix(termtext.Clean(md), "\n"), "\n") {
		r.line(strings.TrimRight(line, " \t"))
	}
	return r.b.String()
}

type renderer struct {
	o      Options
	b      strings.Builder
	fenced bool // inside ``` ... ```
}

var headingCount = regexp.MustCompile(` \(\d+\)$`)

func (r *renderer) line(s string) {
	if strings.HasPrefix(s, "```") {
		r.fenced = !r.fenced
		return
	}
	if r.fenced {
		r.write("  ", "  ", cells(s, style{}))
		return
	}
	switch {
	case s == "":
		r.b.WriteByte('\n')
	case strings.HasPrefix(s, "# "):
		r.write("", "", cells(s[2:], style{bold: true}))
	case strings.HasPrefix(s, "## "):
		title := s[3:]
		r.write("", "", cells(title, style{bold: true, color: r.o.Headings[headingCount.ReplaceAllString(title, "")]}))
	case strings.HasPrefix(s, "> "):
		r.write("│ ", "│ ", inline(s[2:], style{dim: true}))
	case strings.HasPrefix(s, "- "):
		r.write("• ", "  ", inline(s[2:], style{}))
	case strings.HasPrefix(s, "  "):
		r.write("  ", "  ", inline(s[2:], style{}))
	default:
		r.write("", "", inline(s, style{}))
	}
}

// style is how a character looks.
type style struct {
	bold, dim bool
	color     Color
	url       string // makes the character part of a link
}

type cell struct {
	r rune
	s style
}

func cells(text string, s style) []cell {
	out := make([]cell, 0, len(text))
	for _, r := range text {
		out = append(out, cell{r, s})
	}
	return out
}

// inlineRE matches **bold** or [text](url).
var inlineRE = regexp.MustCompile(`\*\*([^*]+)\*\*|\[([^\[\]]+)\]\(([^()\s]+)\)`)

func inline(text string, base style) []cell {
	var out []cell
	for {
		m := inlineRE.FindStringSubmatchIndex(text)
		if m == nil {
			return append(out, cells(text, base)...)
		}
		out = append(out, cells(text[:m[0]], base)...)
		s := base
		switch {
		case m[2] >= 0:
			s.bold, s.dim = true, false
			out = append(out, cells(text[m[2]:m[3]], s)...)
		case namesTarget(text[m[4]:m[5]], text[m[6]:m[7]]):
			s.url, s.color = text[m[6]:m[7]], Cyan
			out = append(out, cells(text[m[4]:m[5]], s)...)
		default:
			out = append(out, cells(text[m[0]:m[1]], base)...)
		}
		text = text[m[1]:]
	}
}

var itemPath = regexp.MustCompile(`^/([^/]+/[^/]+)/(?:pull|issues)/(\d+)$`)

// namesTarget reports whether text is the short name of the pull request,
// issue or repository on GitHub that link leads to: owner/repo#12, #12 or
// owner/repo. A title such as "[octo-org/api#1](https://evil.example)" must not
// become a link that hides where it goes. Links to other hosts, such as a
// GitHub Enterprise Server, stay readable as text.
func namesTarget(text, link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !githubHost(u.Host) || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !printable(link) {
		return false
	}
	if m := itemPath.FindStringSubmatch(u.Path); m != nil {
		return text == m[1]+"#"+m[2] || text == "#"+m[2]
	}
	return u.Path == "/"+text && strings.Count(text, "/") == 1
}

func githubHost(host string) bool {
	return host == "github.com" || strings.HasSuffix(host, ".ghe.com")
}

func printable(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' })
}

// write wraps text and prints it. The first line starts with first, the
// others with rest, which takes the same number of columns.
func (r *renderer) write(first, rest string, text []cell) {
	columns := 0
	if r.o.Width > 0 {
		columns = max(r.o.Width-len([]rune(first)), 1)
	}
	prefix := first
	for _, l := range wrap(text, columns) {
		if prefix == "│ " {
			r.styled(cells(prefix, style{dim: true}))
		} else {
			r.b.WriteString(prefix)
		}
		r.styled(l)
		r.b.WriteByte('\n')
		prefix = rest
	}
}

// wrap breaks text into lines of at most columns columns, at spaces and next
// to wide characters, which Chinese, Japanese and Korean text may break at. A
// longer word gets a line of its own and is not cut, so that a URL can still be
// copied.
func wrap(text []cell, columns int) [][]cell {
	if columns <= 0 {
		return [][]cell{text}
	}
	var lines [][]cell
	start, used := 0, 0
	breakAt, next := -1, -1 // where the line can end, and the next one start
	usedAtNext := 0         // columns used up to next
	for i, c := range text {
		w := columnsOf(c.r)
		if c.r == ' ' {
			breakAt, next, usedAtNext = i, i+1, used+w
		} else if i > start && (w == 2 || columnsOf(text[i-1].r) == 2) && !unicode.IsPunct(c.r) && text[i-1].r != ' ' {
			breakAt, next, usedAtNext = i, i, used
		}
		used += w
		if used > columns && breakAt > start && c.r != ' ' {
			lines = append(lines, text[start:breakAt])
			start, used = next, used-usedAtNext
			breakAt = -1
		}
	}
	return append(lines, text[start:])
}

// columnsOf returns how many columns r takes: 0, 1 or 2.
func columnsOf(r rune) int {
	if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

// styled prints text with escape sequences where the style changes, and ends
// with none in effect.
func (r *renderer) styled(text []cell) {
	var now style
	for _, c := range text {
		if c.s != now {
			r.change(now, c.s)
			now = c.s
		}
		r.b.WriteRune(c.r)
	}
	r.change(now, style{})
}

func (r *renderer) change(from, to style) {
	if from == to {
		return
	}
	if from.url != to.url {
		r.b.WriteString("\x1b]8;;" + to.url + "\x1b\\") // OSC 8; an empty URL ends the link
	}
	from.url, to.url = "", ""
	if r.o.NoColor {
		from.color, to.color = NoColor, NoColor
	}
	if from == to {
		return
	}
	if from != (style{}) {
		r.b.WriteString("\x1b[0m")
	}
	var codes []string
	if to.bold {
		codes = append(codes, "1")
	}
	if to.dim {
		codes = append(codes, "2")
	}
	if to.color != NoColor {
		codes = append(codes, strconv.Itoa(int(to.color)))
	}
	if len(codes) > 0 {
		r.b.WriteString("\x1b[" + strings.Join(codes, ";") + "m")
	}
}
