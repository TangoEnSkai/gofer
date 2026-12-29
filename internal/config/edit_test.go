package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAddExcludedOwners(t *testing.T) {
	const rest = "# mine\nmodel = \"gemini-2.5-pro\" # fast\n\n[limits]\nrequests_per_minute = 5\n"
	for name, tc := range map[string]struct {
		file string
		want string // file content afterwards; "" means unchanged
		list []string
	}{
		"no key": {rest, "exclude_owners = [\"New-Corp\", \"other\"]\n\n" + rest, []string{"New-Corp", "other"}},
		"one line": {
			"exclude_owners = [\"a\"] # work\n" + rest,
			"exclude_owners = [\"New-Corp\", \"other\", \"a\"] # work\n" + rest,
			[]string{"New-Corp", "other", "a"},
		},
		"several lines": {
			"model = \"m\"\nexclude_owners = [\n  \"a\",\n  \"b\",\n]\n",
			"model = \"m\"\nexclude_owners = [\n  \"New-Corp\",\n  \"other\",\n  \"a\",\n  \"b\",\n]\n",
			[]string{"New-Corp", "other", "a", "b"},
		},
		"comments in the list": {
			"exclude_owners = [\n  \"a\", # my employer [contract]\n  # \"b\" ended in May\n]\n",
			"exclude_owners = [\n  \"New-Corp\",\n  \"other\",\n  \"a\", # my employer [contract]\n  # \"b\" ended in May\n]\n",
			[]string{"New-Corp", "other", "a"},
		},
		"comment after the bracket": {
			"exclude_owners = [ # never\n  \"a\"]\n",
			"exclude_owners = [\"New-Corp\", \"other\",  # never\n  \"a\"]\n",
			[]string{"New-Corp", "other", "a"},
		},
		"empty list":    {"exclude_owners = []\n", "exclude_owners = [\"New-Corp\", \"other\"]\n", []string{"New-Corp", "other"}},
		"already there": {"exclude_owners = [\"new-corp\", \"OTHER\"]\n", "", []string{"new-corp", "OTHER"}},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, tc.file)
			if err := AddExcludedOwners(path, "New-Corp", "other", "other"); err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				tc.want = tc.file
			}
			if got, _ := os.ReadFile(path); string(got) != tc.want {
				t.Errorf("file:\n%s\nwant:\n%s", got, tc.want)
			}
			cfg, err := Load(path)
			if err != nil || !slices.Equal(cfg.ExcludeOwners, tc.list) {
				t.Errorf("ExcludeOwners = %q, %v; want %q", cfg.ExcludeOwners, err, tc.list)
			}
		})
	}
}

func TestAddExcludedOwnersNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gofer", "config.toml")
	if err := AddExcludedOwners(path); err != nil || exists(path) {
		t.Errorf("no owners: err = %v, file exists = %v; want nothing written", err, exists(path))
	}
	if err := AddExcludedOwners(path, "example-corp"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || !slices.Equal(cfg.ExcludeOwners, []string{"example-corp"}) || cfg.Model != DefaultModel {
		t.Errorf("config = %+v, %v", cfg, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v; want 0600", fi.Mode(), err)
	}
}

func TestAddExcludedOwnersFollowsSymlink(t *testing.T) {
	target := writeConfig(t, "model = \"m\"\n")
	link := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := AddExcludedOwners(link, "example-corp"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced by a file (%v)", err)
	}
	if data, _ := os.ReadFile(target); !strings.Contains(string(data), "example-corp") {
		t.Errorf("target not changed:\n%s", data)
	}
}

// A file that gofer cannot change with certainty is left alone.
func TestAddExcludedOwnersRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ file, owner, want string }{
		"text of another key": {"model = \"\"\"\nexclude_owners = [\"a\"]\"\"\"\n", "c", `exclude_owners = ["c"]`},
		"invalid file":        {"modle = \"m\"\n", "c", "unknown key"},
		"invalid owner":       {"model = \"m\"\n", "a/b", `"a/b"`},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, tc.file)
			err := AddExcludedOwners(path, tc.owner)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one that contains %q", err, tc.want)
			}
			if got, _ := os.ReadFile(path); string(got) != tc.file {
				t.Errorf("the file was changed:\n%s", got)
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".config-*")); len(left) > 0 {
				t.Errorf("left behind: %q", left)
			}
		})
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
