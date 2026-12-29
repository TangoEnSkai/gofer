package main

import (
	"fmt"
	"io"
	"os"

	"github.com/TangoEnSkai/gofer/internal/result"
	"github.com/TangoEnSkai/gofer/internal/runs"
	"github.com/TangoEnSkai/gofer/internal/termmd"
)

// maxDigestWidth keeps lines readable in a wide window.
const maxDigestWidth = 100

// digestHeadings colours the groups of a digest by how urgent they are.
var digestHeadings = map[string]termmd.Color{
	"Needs action":          termmd.Red,
	"May need a reply":      termmd.Yellow,
	"Stale risk":            termmd.Yellow,
	"Ready to merge":        termmd.Green,
	"Waiting on maintainer": termmd.Blue,
	"Problems":              termmd.Magenta,
	"Merged":                termmd.Green,
	"Targets":               termmd.Cyan,
}

// printRun prints a run's digest, or the run with its digest as JSON.
func (a *app) printRun(out io.Writer, f format, rec runs.Record, md string) error {
	if f.json() {
		return result.Write(out, result.Digest{Header: result.NewHeader(), Run: rec, Markdown: md})
	}
	return a.printDigest(out, md)
}

// printDigest prints a digest: for a person on a terminal, and as the saved
// Markdown everywhere else.
func (a *app) printDigest(out io.Writer, md string) error {
	if a.term.stdoutTTY && os.Getenv("TERM") != "dumb" {
		md = termmd.Render(md, termmd.Options{
			Width:    min(a.term.width, maxDigestWidth),
			NoColor:  os.Getenv("NO_COLOR") != "",
			Headings: digestHeadings,
		})
	}
	_, err := fmt.Fprint(out, md)
	return err
}
