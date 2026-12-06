// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package opencode

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/collectortest"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestDiscoverKinds(t *testing.T) {
	home := t.TempDir()
	testutil.CopyTree(t, testutil.Testdata("opencode"), home)
	c := &Collector{}
	env := map[string]string{"OPENCODE_DB": filepath.Join(home, "sqlite-message", "opencode.db")}
	cfg := collectors.SourceConfig{DefaultPaths: true, Home: home, GOOS: "linux", Env: func(k string) string { return env[k] },
		Paths: []collectors.PathSpec{
			{Path: filepath.Join(home, "legacy", "storage", "message"), Origin: model.OriginFlag},
			{Path: filepath.Join(home, "nope"), Origin: model.OriginFlag},
		}}
	srcs, _ := c.Discover(t.Context(), cfg)
	got := map[string]int{}
	for _, s := range srcs {
		got[string(s.Status)+"/"+s.Kind]++
	}
	if got["ok/sqlite"] != 1 || got["ok/json-tree"] != 1 || got["error/sqlite"] != 1 {
		t.Fatal(got)
	}
	if !c.Installed(t.Context(), collectors.SourceConfig{Home: home, Env: func(string) string { return "" }, GOOS: "linux"}).Installed &&
		!c.Installed(t.Context(), cfg).Installed {
		t.Log("opencode binary absent and no default data dir: not installed")
	}
	var n jsonNum
	if n.UnmarshalJSON([]byte(`"12"`)) != nil || n != "12" || n.UnmarshalJSON([]byte(`null`)) != nil || n != "" || n.UnmarshalJSON([]byte(`"x"`)) == nil {
		t.Error("jsonNum")
	}
	if v, ok := jsonNum("1.0e3").int64(); !ok || v != 1000 {
		t.Error("float ms")
	}
	if _, ok := jsonNum("1.5").int64(); ok {
		t.Error("fraction accepted")
	}
	if toString(int64(3)) != "3" || toString([]byte("b")) != "b" || toString(nil) != "" {
		t.Error("toString")
	}
}

func TestNamedDBAndLegacyIncremental(t *testing.T) {
	dir := t.TempDir()
	testutil.Must(t, testutil.BuildSQLite(testutil.Testdata("opencode", "sqlite-session-message", "opencode.sql"), filepath.Join(dir, "opencode-dev.db")))
	if findDB(dir) == "" || findDB(filepath.Join(dir, "none")) != "" {
		t.Fatal("findDB")
	}
	home := t.TempDir()
	testutil.CopyTree(t, testutil.Testdata("opencode", "legacy"), home)
	c := &Collector{}
	srcs, _ := c.Discover(t.Context(), collectors.SourceConfig{Env: func(string) string { return "" },
		Paths: []collectors.PathSpec{{Path: home, Origin: model.OriginFlag}, {Path: filepath.Join(dir, "opencode-dev.db"), Origin: model.OriginFlag}}})
	if len(srcs) != 2 {
		t.Fatal(srcs)
	}
	sink := collectortest.NewSink()
	for _, s := range srcs {
		if _, err := c.Collect(t.Context(), s, collectors.Checkpoints{}, sink); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range srcs {
		st, _ := c.Collect(t.Context(), s, collectors.Checkpoints(sink.CPs), collectortest.NewSink())
		if st.FilesChanged != 0 {
			t.Errorf("%s re-read unchanged data", s.Kind)
		}
	}
}

// TestDiscoverMacOS resolves the macOS data dirs with a fake home (R4). This is
// path resolution only; it is not a native macOS check.
func TestDiscoverMacOS(t *testing.T) {
	home := t.TempDir()
	lib := filepath.Join(home, "Library", "Application Support", "opencode")
	xdg := filepath.Join(home, ".local", "share", "opencode")
	testutil.CopyTree(t, testutil.Testdata("opencode", "sqlite-2.4.5"), lib)
	testutil.CopyTree(t, testutil.Testdata("opencode", "sqlite-session-message"), xdg)
	c := &Collector{}
	paths := func(goos string) []string {
		srcs, _ := c.Discover(t.Context(), collectors.SourceConfig{DefaultPaths: true, Home: home, GOOS: goos, Env: func(string) string { return "" }})
		var out []string
		for _, s := range srcs {
			if s.Status == model.SourceOK {
				out = append(out, s.Path)
			}
		}
		return out
	}
	mac := paths("darwin")
	if !slices.Contains(mac, filepath.Join(lib, "opencode.db")) || !slices.Contains(mac, filepath.Join(xdg, "opencode.db")) {
		t.Fatalf("darwin sources %v", mac)
	}
	if lin := paths("linux"); slices.Contains(lin, filepath.Join(lib, "opencode.db")) || !slices.Contains(lin, filepath.Join(xdg, "opencode.db")) {
		t.Fatalf("linux sources %v", lin)
	}
	if !c.Installed(t.Context(), collectors.SourceConfig{Home: home, GOOS: "darwin", Env: func(string) string { return "" }}).Installed {
		t.Error("macOS data dir not detected as installed")
	}
}
