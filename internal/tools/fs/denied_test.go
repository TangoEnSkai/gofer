package fs

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Options.Denied applies to every tool: a run started in a parent of a
// deny_dirs directory must not read it, list it, or write to it.
func TestDeniedDirectory(t *testing.T) {
	for name, rg := range grepBackends(t) {
		t.Run(name, func(t *testing.T) {
			w := newTestWorkspace(t, map[string]string{
				"open/a.txt":        "needle\n",
				"secret/b.txt":      "needle\n",
				"secret/deep/c.txt": "needle\n",
				"secret-not/d.txt":  "needle\n",
			})
			w.rg = rg
			secret := filepath.Join(w.root, "secret")
			w.denied = func(p string) bool { return p == secret || strings.HasPrefix(p, secret+"/") }

			const refused = "deny_dirs"
			_, err := w.readFile(readArgs{Path: "secret/b.txt"})
			wantErr(t, err, refused)
			_, err = w.readFile(readArgs{Path: filepath.Join(w.root, "open/../secret/deep/c.txt")})
			wantErr(t, err, refused)
			_, err = w.writeFile(writeArgs{Path: "secret/new.txt", Content: "x"})
			wantErr(t, err, refused)
			_, err = w.editFile(editArgs{Path: "secret/b.txt", OldString: "needle", NewString: "x"})
			wantErr(t, err, refused)
			_, err = w.grep(t.Context(), grepArgs{Pattern: "needle", Path: "secret"})
			wantErr(t, err, refused)
			_, err = w.glob(t.Context(), globArgs{Pattern: "*", Path: "secret/deep"})
			wantErr(t, err, refused)

			g, err := w.grep(t.Context(), grepArgs{Pattern: "needle"})
			if want := []string{"open/a.txt:1:needle", "secret-not/d.txt:1:needle"}; err != nil || !slices.Equal(g.Matches, want) {
				t.Errorf("grep = %q, %v; want %q", g.Matches, err, want)
			}
			// A skipped match must not use up the limit.
			g, err = w.grep(t.Context(), grepArgs{Pattern: "needle", MaxResults: 2})
			if err != nil || len(g.Matches) != 2 || g.Note != "" {
				t.Errorf("grep with a limit = %+v, %v; want both allowed matches and no note", g, err)
			}
			f, err := w.glob(t.Context(), globArgs{Pattern: "**/*.txt"})
			slices.Sort(f.Files)
			if want := []string{"open/a.txt", "secret-not/d.txt"}; err != nil || !slices.Equal(f.Files, want) {
				t.Errorf("glob = %q, %v; want %q", f.Files, err, want)
			}
		})
	}
}
