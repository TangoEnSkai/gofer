// Package result defines the JSON that gofer gives to other programs: what
// `gofer routine` and `gofer doctor` print with --output json, and what
// `gofer mcp serve` is going to return.
//
// Everything has a schema version. Adding a field does not change it, so
// readers must ignore fields that they do not know. Removing or renaming a
// field, or changing its meaning, raises SchemaVersion.
package result

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/TangoEnSkai/gofer/internal/runs"
)

// SchemaVersion is the version of every type in this package.
const SchemaVersion = 1

// Header starts every result.
type Header struct {
	SchemaVersion int `json:"schema_version"`
}

// NewHeader returns the header of this version.
func NewHeader() Header { return Header{SchemaVersion} }

// Digest is one run of a routine.
type Digest struct {
	Header
	Run runs.Record `json:"run"`
	// Markdown is the digest as a person reads it.
	Markdown string `json:"digest_markdown"`
}

// Runs are the recorded runs of a routine, newest first.
type Runs struct {
	Header
	Routine string        `json:"routine"`
	Runs    []runs.Record `json:"runs"`
}

// Routines are the routines that have a spec.
type Routines struct {
	Header
	Routines []Routine `json:"routines"`
	// Error says which specs could not be read. They are not listed.
	Error string `json:"error,omitempty"`
}

// Routine is a routine and the state of its schedule.
type Routine struct {
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Schedule    string  `json:"schedule"` // cron
	Notify      string  `json:"notify"`
	Launchd     Launchd `json:"launchd"`
	// LastRun is null when the routine has never run.
	LastRun      *LastRun `json:"last_run"`
	LastRunError string   `json:"last_run_error,omitempty"`
}

// Launchd is the state of a routine's launchd agent. A routine runs on its
// schedule only when the agent is loaded.
type Launchd struct {
	Installed    bool   `json:"installed"`
	Loaded       bool   `json:"loaded"`
	LastExitCode *int   `json:"last_exit_code"` // null when it has not run
	Error        string `json:"error,omitempty"`
}

// LastRun is a routine's newest run.
type LastRun struct {
	ID        string    `json:"id"`
	StartedAt time.Time `json:"started_at"`
	Status    string    `json:"status"`
}

// Doctor is the outcome of the setup checks.
type Doctor struct {
	Header
	// OK is false when at least one finding is an error.
	OK       bool      `json:"ok"`
	Findings []Finding `json:"findings"`
}

// Finding is one line of `gofer doctor`.
type Finding struct {
	Level   string `json:"level"` // ok, warn, or error
	Check   string `json:"check"` // e.g. credentials
	Routine string `json:"routine,omitempty"`
	Message string `json:"message"`
}

// Write writes v to w as indented JSON.
func Write(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("write JSON: %w", err)
	}
	return nil
}
