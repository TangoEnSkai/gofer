package main

import "golang.org/x/sys/unix"

// flushInput discards what was typed on the terminal fd but not yet read. It
// is best effort: lineReader.discard drops whole lines anyway.
func flushInput(fd int) {
	_ = unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, unix.TCIFLUSH)
}
