package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

// format is the value of the --output flag of commands that print a result for
// people or for programs.
type format string

func (f *format) String() string { return string(*f) }
func (f *format) Type() string   { return "string" }

func (f *format) Set(s string) error {
	if s != outputText && s != outputJSON {
		return fmt.Errorf("want %s or %s", outputText, outputJSON)
	}
	*f = format(s)
	return nil
}

func (f format) json() bool { return f == outputJSON }

// addOutputFlag adds --output to cmd.
func addOutputFlag(cmd *cobra.Command, f *format) {
	*f = outputText
	cmd.Flags().Var(f, "output", "output format: text or json (docs/specs/json-output.md)")
}
