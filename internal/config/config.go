// Package config loads gofer's user configuration from a TOML file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"golang.org/x/text/unicode/norm"
)

// Defaults applied when the config file omits a value.
const (
	DefaultModel             = "gemini-flash-latest"
	DefaultRequestsPerMinute = 10
)

// ownerRE matches GitHub account names, including managed users, whose names
// contain an underscore.
var ownerRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)

// Config is gofer's user configuration.
//
//	model = "gemini-flash-latest"
//	deny_dirs = ["~/work"]
//	exclude_owners = ["example-corp"]
//
//	[limits]
//	requests_per_minute = 10
type Config struct {
	// Model is the Gemini model name.
	Model string `toml:"model"`
	// DenyDirs lists directories whose contents must never be sent to the
	// model (free-tier data-use guard). Load expands a leading "~".
	DenyDirs []string `toml:"deny_dirs"`
	// ExcludeOwners lists GitHub organisations and users whose repositories
	// gofer must never query (ADR-0009). Case does not matter.
	ExcludeOwners []string `toml:"exclude_owners"`
	Limits        Limits   `toml:"limits"`
}

// Limits bounds gofer's use of the model API.
type Limits struct {
	// RequestsPerMinute caps model requests.
	RequestsPerMinute int `toml:"requests_per_minute"`
}

// Default returns the configuration used when no file exists.
func Default() Config {
	return Config{
		Model:  DefaultModel,
		Limits: Limits{RequestsPerMinute: DefaultRequestsPerMinute},
	}
}

// DefaultPath returns $XDG_CONFIG_HOME/gofer/config.toml, or
// ~/.config/gofer/config.toml when XDG_CONFIG_HOME is unset or relative.
func DefaultPath() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "gofer", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("config: %w", err)
	}
	return filepath.Join(home, ".config", "gofer", "config.toml"), nil
}

// Load reads the config file at path. A missing file yields Default(). A
// malformed file, an unknown key, or an invalid value is an error, so that a
// typo cannot silently disable the deny list.
func Load(path string) (Config, error) {
	cfg := Default()
	md, err := toml.DecodeFile(path, &cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if keys := md.Undecoded(); len(keys) > 0 {
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.String()
		}
		return Config{}, fmt.Errorf("config %s: unknown key(s): %s", path, strings.Join(names, ", "))
	}
	if err := cfg.normalize(); err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

// normalize validates values and expands "~" in DenyDirs.
func (c *Config) normalize() error {
	if strings.TrimSpace(c.Model) == "" {
		return errors.New("model must not be empty")
	}
	if c.Limits.RequestsPerMinute <= 0 {
		return fmt.Errorf("limits.requests_per_minute must be positive, got %d", c.Limits.RequestsPerMinute)
	}
	for i, d := range c.DenyDirs {
		p, err := expandHome(d)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(p) {
			return fmt.Errorf("deny_dirs entry %q must be an absolute path or start with ~/", d)
		}
		c.DenyDirs[i] = filepath.Clean(p)
	}
	for _, o := range c.ExcludeOwners {
		if !ownerRE.MatchString(o) {
			return fmt.Errorf("exclude_owners entry %q must be a GitHub organisation or user name, without a repository or URL", o)
		}
	}
	return nil
}

// IsDenied reports whether dir is equal to or inside any of c.DenyDirs.
// Paths are compared as cleaned absolute paths after resolving symlinks for
// the parts that exist, so /tmp and /private/tmp match on macOS. On macOS the
// comparison is also case-insensitive, like the default file system.
func (c Config) IsDenied(dir string) (bool, error) {
	if len(c.DenyDirs) == 0 {
		return false, nil
	}
	target, err := canonical(dir)
	if err != nil {
		return false, err
	}
	denied, err := c.DenyFunc()
	if err != nil {
		return false, err
	}
	return denied(target), nil
}

// DenyFunc returns a function that reports whether a path is equal to or
// inside any of c.DenyDirs. It is cheap enough to call for every directory of
// a walk, because it expects an absolute path whose symlinks the caller has
// already resolved.
func (c Config) DenyFunc() (func(path string) bool, error) {
	roots := make([]string, len(c.DenyDirs))
	for i, d := range c.DenyDirs {
		var err error
		if roots[i], err = canonical(d); err != nil {
			return nil, err
		}
	}
	return func(path string) bool {
		return slices.ContainsFunc(roots, func(root string) bool { return within(path, root) })
	}, nil
}

// within reports whether path is root or lies inside it. Both must be clean
// absolute paths.
func within(path, root string) bool {
	path, root = fold(path), fold(root)
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// fold maps names that macOS treats as the same file to the same string. APFS
// ignores case, and whether a letter such as "é" or "업" is stored as one code
// point or as several.
func fold(path string) string {
	if runtime.GOOS != "darwin" {
		return path
	}
	return strings.ToLower(norm.NFC.String(path))
}

// canonical returns p as a clean absolute path with symlinks resolved for its
// longest existing prefix; the non-existent remainder is appended as is.
func canonical(p string) (string, error) {
	p, err := expandHome(p)
	if err != nil {
		return "", err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return "", err
	}
	var rest []string
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(append([]string{resolved}, rest...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p, nil
		}
		rest = append([]string{filepath.Base(p)}, rest...)
		p = parent
	}
}

// expandHome replaces a leading "~" or "~/" with the user's home directory.
func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("expand %q: %w", p, err)
	}
	return filepath.Join(home, p[1:]), nil
}
