// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cursor

import (
	"path/filepath"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestDiscoverAndHelpers(t *testing.T) {
	home := t.TempDir()
	testutil.CopyTree(t, testutil.Testdata("cursor"), filepath.Join(home, ".config", "Cursor"))
	c := &Collector{}
	cfg := collectors.SourceConfig{DefaultPaths: true, Home: home, GOOS: "linux", Env: func(string) string { return "" },
		Paths: []collectors.PathSpec{{Path: filepath.Join(home, ".config", "Cursor"), Origin: model.OriginFlag},
			{Path: filepath.Join(home, "none"), Origin: model.OriginFlag}}}
	srcs, _ := c.Discover(t.Context(), cfg)
	if len(srcs) != 2 || srcs[0].Status != model.SourceOK || srcs[1].Status != model.SourceError {
		t.Fatalf("%+v", srcs)
	}
	if !c.Installed(t.Context(), cfg).Installed {
		t.Error("config dir not detected")
	}
	for m, want := range map[string]string{"claude-4.5-sonnet": "anthropic", "gpt-5": "openai", "o3": "openai", "gemini-3": "google", "grok-4.7": "xai", "auto": "unknown"} {
		if got := providerOf(m); got != want {
			t.Errorf("%s = %s", m, got)
		}
	}
	if str([]byte("a")) != "a" || str(int64(5)) != "5" || str(nil) != "" {
		t.Error("str")
	}
}

// TestDiscoverMacOS resolves the macOS location with a fake home (R7). This is
// path resolution only; it is not a native macOS check.
func TestDiscoverMacOS(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Library", "Application Support", "Cursor")
	testutil.CopyTree(t, testutil.Testdata("cursor"), root)
	c := &Collector{}
	cfg := func(goos string) collectors.SourceConfig {
		return collectors.SourceConfig{DefaultPaths: true, Home: home, GOOS: goos, Env: func(string) string { return "" }}
	}
	want := filepath.Join(root, "User", "globalStorage", "state.vscdb")
	srcs, _ := c.Discover(t.Context(), cfg("darwin"))
	if len(srcs) != 1 || srcs[0].Status != model.SourceOK || srcs[0].Path != want {
		t.Fatalf("darwin: %+v", srcs)
	}
	if !c.Installed(t.Context(), cfg("darwin")).Installed {
		t.Error("macOS config dir not detected as installed")
	}
	for _, s := range must(c.Discover(t.Context(), cfg("linux"))) {
		if s.Path == want && s.Status == model.SourceOK {
			t.Fatal("linux probed the macOS path")
		}
	}
}

func must[T any](v T, _ error) T { return v }
