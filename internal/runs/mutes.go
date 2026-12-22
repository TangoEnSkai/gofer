package runs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// mutesFile lies next to a routine's runs. Prune never removes it.
const mutesFile = "mutes.json"

// Mute hides a pull request from a routine's digest for a while. The gatherer
// decides whether something has happened that ends it early.
type Mute struct {
	URL    string    `json:"url"`
	Repo   string    `json:"repo"`
	Number int       `json:"number"`
	Title  string    `json:"title,omitempty"`
	At     time.Time `json:"at"`
	Until  time.Time `json:"until"`
	// CIFailing says that CI was already failing, so that this is no news.
	CIFailing bool `json:"ci_failing,omitempty"`
}

// Is reports whether m mutes the given pull request. GitHub ignores the case
// of repository names.
func (m Mute) Is(repo string, number int) bool {
	return m.Number == number && strings.EqualFold(m.Repo, repo)
}

// Mutes returns the routine's mutes, including the ones that have run out.
func (s Store) Mutes(name string) ([]Mute, error) {
	dir, err := s.routineDir(name)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, mutesFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("runs: %w", err)
	}
	var mutes []Mute
	if err := json.Unmarshal(data, &mutes); err != nil {
		return nil, fmt.Errorf("runs: %s: %w", path, err)
	}
	return mutes, nil
}

// SetMutes replaces the routine's mutes.
func (s Store) SetMutes(name string, mutes []Mute) error {
	dir, err := s.routineDir(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("runs: %w", err)
	}
	if mutes == nil {
		mutes = []Mute{}
	}
	data, err := json.MarshalIndent(mutes, "", "  ")
	if err != nil {
		return fmt.Errorf("runs: %w", err)
	}
	return writeAtomic(filepath.Join(dir, mutesFile), append(data, '\n'))
}
