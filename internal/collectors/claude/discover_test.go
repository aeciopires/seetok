// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package claude

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestDiscoverPathKinds(t *testing.T) {
	home := t.TempDir()
	testutil.CopyTree(t, testutil.Testdata("claude", "2.1"), filepath.Join(home, ".claude"))
	file := filepath.Join(home, ".claude", "projects", "-home-user-project-2", "22222222-2222-4222-8222-222222222222.jsonl")
	notes := filepath.Join(home, "notes.txt")
	os.WriteFile(notes, []byte("x"), 0o644)
	c := &Collector{}
	cfg := collectors.SourceConfig{DefaultPaths: true, Home: home, Env: func(string) string { return "" }, GOOS: "linux",
		Paths: []collectors.PathSpec{
			{Path: filepath.Join(home, ".claude"), Origin: model.OriginFlag}, // root -> projects (same as default)
			{Path: file, Origin: model.OriginEnv},
			{Path: filepath.Join(home, "missing"), Origin: model.OriginConfig},
			{Path: notes, Origin: model.OriginFlag},
		}}
	srcs, err := c.Discover(t.Context(), cfg)
	testutil.Must(t, err)
	kinds := map[string]int{}
	for _, s := range srcs {
		kinds[string(s.Status)+"/"+s.Kind]++
	}
	if kinds["ok/jsonl-tree"] != 1 || kinds["ok/jsonl-file"] != 1 || kinds["error/jsonl-tree"] != 2 {
		t.Fatalf("%v", kinds)
	}
	for _, s := range srcs {
		if s.Kind == "jsonl-file" {
			st, err := c.Collect(t.Context(), s, collectors.Checkpoints{}, nopSink{})
			if err != nil || st.FilesSeen != 1 {
				t.Fatal(st, err)
			}
		}
	}
	if !c.Installed(t.Context(), cfg).Installed {
		t.Error("data directory not detected")
	}
	if detailFor(os.ErrPermission) != "permission denied" || statusFor(os.ErrPermission) != model.SourcePermissionDenied {
		t.Error("status helpers")
	}
}

type nopSink struct{}

func (nopSink) Event(model.UsageEvent) error      { return nil }
func (nopSink) Checkpoint(model.SourceFile) error { return nil }
