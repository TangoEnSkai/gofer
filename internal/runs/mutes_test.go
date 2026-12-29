package runs

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMutes(t *testing.T) {
	s := newStore(t)
	if got, err := s.Mutes("pr-digest"); got != nil || err != nil {
		t.Errorf("no file: %v, %v", got, err)
	}
	at := time.Date(2026, 9, 26, 9, 0, 0, 0, time.UTC)
	want := []Mute{{URL: "u", Repo: "octo/a", Number: 1, Title: "t", At: at, Until: at.AddDate(0, 0, 14), CIFailing: true}}
	if err := s.SetMutes("pr-digest", want); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Mutes("pr-digest"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Mutes = %+v, %v; want %+v", got, err, want)
	}
	if !want[0].Is("Octo/A", 1) || want[0].Is("octo/a", 2) || want[0].Is("octo/b", 1) {
		t.Error("Is compares wrongly")
	}

	// The file is private, and it is neither a run nor pruned with the runs.
	path := filepath.Join(s.Dir, "pr-digest", mutesFile)
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v; want 0600", fi.Mode(), err)
	}
	save(t, s, record("pr-digest", at), "a")
	save(t, s, record("pr-digest", at.Add(time.Hour)), "b")
	if err := s.Prune("pr-digest", 1); err != nil {
		t.Fatal(err)
	}
	if recs, err := s.List("pr-digest", 0); err != nil || len(recs) != 1 {
		t.Errorf("%d runs, %v; want 1", len(recs), err)
	}
	if got, err := s.Mutes("pr-digest"); err != nil || len(got) != 1 {
		t.Errorf("after Prune: %v, %v", got, err)
	}

	if err := s.SetMutes("pr-digest", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Mutes("pr-digest"); err != nil || len(got) != 0 {
		t.Errorf("after clearing: %v, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mutes("pr-digest"); err == nil {
		t.Error("a damaged file is not reported")
	}
	if err := s.SetMutes("../x", nil); err == nil {
		t.Error("an invalid routine name was accepted")
	}
}
