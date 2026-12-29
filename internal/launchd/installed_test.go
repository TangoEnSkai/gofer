package launchd

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

func installedJob(t *testing.T) Job {
	t.Helper()
	schedule, err := ParseSchedule("0 9 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	return Job{
		Name:       "pr-digest",
		Executable: "/Users/me/go/bin/gofer",
		Args:       []string{"--config", "/Users/me/a & b.toml", "routine", "run", "pr-digest"},
		Schedule:   schedule,
		LogPath:    "/Users/me/.local/state/gofer/logs/pr-digest.log",
		Env:        map[string]string{"XDG_STATE_HOME": "/Users/me/<state>"},
	}
}

func TestReadInstalled(t *testing.T) {
	m := Manager{AgentsDir: t.TempDir()}
	if _, err := m.ReadInstalled("pr-digest"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("not installed: err = %v, want fs.ErrNotExist", err)
	}

	job := installedJob(t)
	data, err := job.Plist()
	if err != nil {
		t.Fatal(err)
	}
	path, _ := m.PlistPath("pr-digest")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := m.ReadInstalled("pr-digest")
	if err != nil {
		t.Fatal(err)
	}
	if want := append([]string{job.Executable}, job.Args...); !slices.Equal(in.ProgramArguments, want) {
		t.Errorf("ProgramArguments = %q, want %q", in.ProgramArguments, want)
	}
	if !maps.Equal(in.Env, job.env()) || in.LogPath != job.LogPath {
		t.Errorf("Env = %v, LogPath = %q", in.Env, in.LogPath)
	}
}

func TestInstalledMatches(t *testing.T) {
	job := installedJob(t)
	data, err := job.Plist()
	if err != nil {
		t.Fatal(err)
	}
	// Agents installed before #60 ran at background priority.
	old := strings.Replace(string(data), "<string>Standard</string>", "<string>Background</string>", 1)
	other := installedJob(t)
	other.Schedule, _ = ParseSchedule("30 8 * * 1-5")

	for name, tc := range map[string]struct {
		plist string
		job   Job
		want  bool
	}{
		"same":              {string(data), job, true},
		"formatting":        {strings.ReplaceAll(string(data), "\t", "  "), job, true},
		"older gofer":       {old, job, false},
		"schedule in spec":  {string(data), other, false},
		"extra boolean key": {strings.Replace(string(data), "<dict>\n", "<dict>\n<key>Disabled</key><true/>\n", 1), job, false},
	} {
		t.Run(name, func(t *testing.T) {
			in, err := parseInstalled([]byte(tc.plist))
			if err != nil {
				t.Fatal(err)
			}
			got, err := in.Matches(tc.job)
			if err != nil || got != tc.want {
				t.Errorf("Matches = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestParseInstalledErrors(t *testing.T) {
	for name, plist := range map[string]string{
		"empty":            "",
		"not XML":          "bplist00",
		"cut off":          "<plist><dict><key>Label</key>",
		"no value":         "<plist><dict><key>Label</key></dict></plist>",
		"value before key": "<plist><dict><string>x</string></dict></plist>",
		"not a dictionary": "<plist><string>x</string></plist>",
		"no arguments":     "<plist><dict></dict></plist>",
		"bad argument":     "<plist><dict><key>ProgramArguments</key><array><integer>1</integer></array></dict></plist>",
		"unsupported":      "<plist><dict><key>a</key><data>AA==</data></dict></plist>",
		"too deep":         "<plist><dict><key>a</key>" + strings.Repeat("<array>", 40) + strings.Repeat("</array>", 40) + "</dict></plist>",
	} {
		t.Run(name, func(t *testing.T) {
			if in, err := parseInstalled([]byte(plist)); err == nil {
				t.Errorf("parsed as %+v, want an error", in)
			}
		})
	}
}
