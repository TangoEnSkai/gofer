//go:build !darwin

package main

// flushInput does nothing: gofer only supports macOS.
func flushInput(int) {}
