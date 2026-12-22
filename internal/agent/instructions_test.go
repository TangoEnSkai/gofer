package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadProjectInstructions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"none", nil, ""},
		{"agents preferred", map[string]string{"AGENTS.md": "a", "CLAUDE.md": "c", "GEMINI.md": "g"}, "a"},
		{"claude fallback", map[string]string{"CLAUDE.md": "c", "GEMINI.md": "g"}, "c"},
		{"gemini fallback", map[string]string{"GEMINI.md": "g"}, "g"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tc.files {
				writeFile(t, dir, name, content)
			}
			got, err := LoadProjectInstructions(dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoadProjectInstructionsTruncates(t *testing.T) {
	dir := t.TempDir()
	// A multi-byte rune straddles the cap so the cut must back off.
	content := strings.Repeat("a", maxProjectInstructions-1) + "é" + strings.Repeat("b", 100)
	writeFile(t, dir, "AGENTS.md", content)

	got, err := LoadProjectInstructions(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, note, ok := strings.Cut(got, "\n\n[gofer: AGENTS.md truncated")
	if !ok {
		t.Fatalf("no truncation note in the last 80 bytes: %q", got[len(got)-80:])
	}
	if !strings.Contains(note, "32 KiB") {
		t.Errorf("note = %q, want it to name the 32 KiB cap", note)
	}
	if body != strings.Repeat("a", maxProjectInstructions-1) {
		t.Errorf("body has %d bytes, want %d", len(body), maxProjectInstructions-1)
	}
	if !utf8.ValidString(got) {
		t.Error("truncated instructions are not valid UTF-8")
	}

	// Exactly at the cap is not truncated.
	writeFile(t, dir, "AGENTS.md", strings.Repeat("x", maxProjectInstructions))
	if got, err := LoadProjectInstructions(dir, nil); err != nil || len(got) != maxProjectInstructions {
		t.Errorf("at cap: len = %d, err = %v", len(got), err)
	}
}

func TestLoadProjectInstructionsUnreadable(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "AGENTS.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProjectInstructions(dir, nil); err == nil {
		t.Error("AGENTS.md is a directory: want error")
	}
}

// Project instructions may come from somebody else's repository, so a link
// must not pull in a file from elsewhere.
func TestLoadProjectInstructionsConfined(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	for path, content := range map[string]string{
		filepath.Join(base, "id_ed25519"):           "PRIVATE KEY",
		filepath.Join(repo, "docs", "agents.md"):    "shared rules",
		filepath.Join(repo, "secret", "plan.md"):    "CONFIDENTIAL",
		filepath.Join(base, "repo-evil", "rule.md"): "PRIVATE KEY",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	denied := func(p string) bool { return strings.Contains(p, "/secret/") }
	for link, want := range map[string]string{
		"../id_ed25519":                   "links outside the working directory",
		filepath.Join(base, "id_ed25519"): "links outside the working directory",
		"../repo-evil/rule.md":            "links outside the working directory",
		"secret/plan.md":                  "links into a deny_dirs directory",
		"docs/agents.md":                  "shared rules",
	} {
		file := filepath.Join(repo, "AGENTS.md")
		os.Remove(file)
		if err := os.Symlink(link, file); err != nil {
			t.Fatal(err)
		}
		got, err := LoadProjectInstructions(repo, denied)
		if err != nil || !strings.Contains(got, want) || strings.Contains(got, "PRIVATE") || strings.Contains(got, "CONFIDENTIAL") {
			t.Errorf("AGENTS.md -> %s: %q, %v; want %q", link, got, err, want)
		}
	}
}
