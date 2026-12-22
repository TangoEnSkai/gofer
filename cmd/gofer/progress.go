package main

import (
	"fmt"
	"io"
	"os"
)

// clearLine returns to the start of the line and deletes it.
const clearLine = "\r\x1b[K"

// progressLine shows on one line of the terminal how far a run is, for the
// person waiting for it. show is nil when nobody is: standard error is a file,
// or launchd started the run. finish removes the line.
func (a *app) progressLine(errOut io.Writer, scheduled bool) (show func(done, total int), finish func()) {
	if scheduled || !a.term.stderrTTY || os.Getenv("TERM") == "dumb" {
		return nil, func() {}
	}
	shown := false
	show = func(done, total int) {
		shown = true
		fmt.Fprintf(errOut, "%schecked %d of %d pull requests", clearLine, done, total)
	}
	return show, func() {
		if shown {
			fmt.Fprint(errOut, clearLine)
		}
	}
}
