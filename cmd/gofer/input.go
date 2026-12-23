package main

import (
	"bufio"
	"io"
	"os"
	"time"

	"golang.org/x/term"
)

// typeAheadQuiet is how long the input must stay silent before a paste counts
// as complete. The lines of a paste arrive together, far closer than this.
const typeAheadQuiet = 50 * time.Millisecond

// lineReader reads lines in the background, so that lines that were already
// there when a question is asked can be told from the answer to it.
type lineReader struct {
	in    io.Reader
	lines chan string // closed at the end of the input
	err   error       // why reading stopped; valid once lines is closed
}

func newLineReader(in io.Reader) *lineReader {
	r := &lineReader{in: in, lines: make(chan string)}
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			r.lines <- sc.Text()
		}
		r.err = sc.Err()
		close(r.lines)
	}()
	return r
}

// prompt returns the next line together with the lines that arrive right after
// it, so that a pasted text is one prompt. ok is false at the end of the input.
//
// The terminal only passes on complete lines: a last pasted line without a
// newline is not part of the prompt.
func (r *lineReader) prompt() (text string, ok bool) {
	text, ok = <-r.lines
	if !ok {
		return "", false
	}
	quiet := time.NewTimer(typeAheadQuiet)
	defer quiet.Stop()
	for {
		select {
		case line, open := <-r.lines:
			if !open {
				return text, true
			}
			text += "\n" + line
			quiet.Reset(typeAheadQuiet)
		case <-quiet.C:
			return text, true
		}
	}
}

// discard drops everything typed so far and returns how many lines that was.
// open is false when the input has ended.
func (r *lineReader) discard() (n int, open bool) {
	// The terminal also holds a last line without a newline, which would
	// become the start of the answer.
	if f, ok := r.in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		flushInput(int(f.Fd()))
	}
	quiet := time.NewTimer(typeAheadQuiet)
	defer quiet.Stop()
	for {
		select {
		case _, ok := <-r.lines:
			if !ok {
				return n, false
			}
			n++
			quiet.Reset(typeAheadQuiet)
		case <-quiet.C:
			return n, true
		}
	}
}
