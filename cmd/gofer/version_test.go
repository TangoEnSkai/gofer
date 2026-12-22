package main

import (
	"runtime/debug"
	"testing"
)

func TestVersion(t *testing.T) {
	old := version
	version = "v1.2.3" // as set by -ldflags "-X main.version=v1.2.3"
	t.Cleanup(func() { version = old })

	for _, args := range [][]string{{"version"}, {"--version"}} {
		stdout, stderr, code := execute(t, testApp(t), args...)
		if code != 0 || stdout != "gofer v1.2.3\n" || stderr != "" {
			t.Errorf("gofer %v: code %d, stdout %q, stderr %q; want 0, %q, empty", args, code, stdout, stderr, "gofer v1.2.3\n")
		}
	}
}

func TestBuildVersion(t *testing.T) {
	for _, tc := range []struct{ ldflags, module, want string }{
		{"v1.2.3", "v0.0.0-20261223-abc", "v1.2.3"},
		{"dev", "v0.1.0", "v0.1.0"},
		{"dev", "(devel)", "dev"},
		{"dev", "", "dev"},
	} {
		if got := buildVersion(tc.ldflags, &debug.BuildInfo{Main: debug.Module{Version: tc.module}}); got != tc.want {
			t.Errorf("buildVersion(%q, %q) = %q, want %q", tc.ldflags, tc.module, got, tc.want)
		}
	}
}
