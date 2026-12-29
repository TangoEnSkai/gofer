package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// ValidOwner reports whether s can be an entry of exclude_owners.
func ValidOwner(s string) bool { return ownerRE.MatchString(s) }

// newFileFormat is a config file that only excludes owners.
const newFileFormat = `# gofer configuration. All settings are listed in the README.

# GitHub organisations and users whose repositories gofer must never query.
%s
`

// excludeOwnersRE matches the start of the exclude_owners array of a config
// file, up to and including its opening bracket.
var excludeOwnersRE = regexp.MustCompile(`(?m)^[ \t]*exclude_owners[ \t]*=[ \t]*\[`)

// AddExcludedOwners adds owners to exclude_owners in the config file at path,
// creating the file if it does not exist. Everything else in an existing file
// stays as it is, comments included. The file is only replaced after the new
// content has been checked to have exactly this effect.
func AddExcludedOwners(path string, owners ...string) error {
	cfg, err := Load(path)
	if err != nil {
		return err
	}
	var added, quoted []string
	for _, o := range owners {
		if !ValidOwner(o) {
			return fmt.Errorf("config: %q is not a GitHub organisation or user name", o)
		}
		if !slices.ContainsFunc(slices.Concat(cfg.ExcludeOwners, added), func(have string) bool { return strings.EqualFold(have, o) }) {
			added = append(added, o)
			quoted = append(quoted, `"`+o+`"`) // an owner name needs no escapes
		}
	}
	if len(added) == 0 {
		return nil
	}
	// The new ones come first: then an existing list needs no other change,
	// whatever comments and line breaks it has.
	want := cfg
	want.ExcludeOwners = slices.Concat(added, cfg.ExcludeOwners)
	line := "exclude_owners = [" + strings.Join(quoted, ", ") + "]"

	perm := fs.FileMode(0o600)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("config: %w", err)
		}
		data = fmt.Appendf(nil, newFileFormat, line)
	case err != nil:
		return fmt.Errorf("config: %w", err)
	default:
		// A dotfiles repository may keep the real file elsewhere.
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return fmt.Errorf("config: %w", err)
		}
		if fi, err := os.Stat(path); err == nil {
			perm = fi.Mode().Perm()
		}
		if loc := excludeOwnersRE.FindIndex(data); loc != nil {
			data = slices.Concat(data[:loc[1]], []byte(listItems(quoted, data[loc[1]:])), data[loc[1]:])
		} else {
			// Before the first table, so that the key belongs to none.
			data = append([]byte(line+"\n\n"), data...)
		}
	}
	return replaceFile(path, data, perm, want)
}

// listItems formats quoted for the start of an array that goes on with rest:
// on lines of their own if rest starts with a line break.
func listItems(quoted []string, rest []byte) string {
	next := strings.TrimLeft(string(rest), " \t")
	switch {
	case strings.HasPrefix(next, "]"):
		return strings.Join(quoted, ", ")
	case strings.HasPrefix(next, "\n"), strings.HasPrefix(next, "\r\n"):
		return "\n  " + strings.Join(quoted, ",\n  ") + ","
	}
	return strings.Join(quoted, ", ") + ", "
}

// replaceFile writes data to a file next to path, and moves it to path if it
// loads as want.
func replaceFile(path string, data []byte, perm fs.FileMode, want Config) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	defer os.Remove(f.Name()) // Fails harmlessly after a successful rename.
	_, err = f.Write(data)
	err = errors.Join(err, f.Chmod(perm), f.Sync(), f.Close())
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if got, err := Load(f.Name()); err != nil || !reflect.DeepEqual(got, want) {
		return fmt.Errorf("config: cannot change %s safely; edit it so that it has: exclude_owners = [%s]",
			path, `"`+strings.Join(want.ExcludeOwners, `", "`)+`"`)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}
