// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package collectors

import (
	"io/fs"
	"os"
	"testing"

	"github.com/aeciopires/seetok/internal/model"
)

func TestExpandTemplate(t *testing.T) {
	env := func(k string) string { return map[string]string{"X": "/x", "REL": "rel"}[k] }
	cases := map[string]string{"~/a": "/home/u/a", "$X/b": "/x/b", "$MISSING/c": "", "$REL/d": "", "~": "/home/u", "/abs//e/": "/abs/e"}
	for in, want := range cases {
		if got := ExpandTemplate(in, "/home/u", env); got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
	if ExpandTemplate("~/a", "", env) != "" {
		t.Error("no home")
	}
}

func TestCandidatePaths(t *testing.T) {
	d := Descriptor{DefaultPaths: map[string][]string{"linux": {"~/a", "$UNSET/b"}, "darwin": {"~/m"}}}
	cfg := SourceConfig{DefaultPaths: true, Home: "/h", Env: func(string) string { return "" }, GOOS: "linux",
		Paths: []PathSpec{{Path: "/c/", Origin: model.OriginFlag}, {Path: "/h/a", Origin: model.OriginEnv}}}
	got := CandidatePaths(d, cfg)
	if len(got) != 2 || got[0].Path != "/c" || got[1].Path != "/h/a" || got[1].Origin != model.OriginEnv {
		t.Fatalf("%+v", got)
	}
	cfg.DefaultPaths, cfg.GOOS = true, "darwin"
	cfg.Paths = nil
	if got := CandidatePaths(d, cfg); len(got) != 1 || got[0].Path != "/h/m" {
		t.Fatalf("%+v", got)
	}
}

func TestHelpers(t *testing.T) {
	if StatusFromError(nil) != model.SourceOK || StatusFromError(fs.ErrPermission) != model.SourcePermissionDenied ||
		StatusFromError(fs.ErrNotExist) != model.SourceNotInstalled || StatusFromError(os.ErrClosed) != model.SourceError {
		t.Error("StatusFromError")
	}
	if !ValidTokens(0, MaxTokenValue) || ValidTokens(-1) || ValidTokens(MaxTokenValue+1) {
		t.Error("ValidTokens")
	}
	var st model.SourceStats
	if !RecoverRecord(&st, func() { panic("SEETOK_CANARY_X") }) || st.Skipped[SkipPanicRecovered] != 1 {
		t.Error("RecoverRecord")
	}
	if RecoverRecord(&st, func() {}) {
		t.Error("no panic")
	}
	d := Descriptor{Capabilities: []string{CapBillable}, Binaries: []string{"sh"}, AppBundles: []string{"/"}}
	if !d.Has(CapBillable) || d.Has(CapCacheTokens) {
		t.Error("Has")
	}
	if !DetectInstalled(d, "linux").Installed || !DetectInstalled(Descriptor{AppBundles: []string{"/"}}, "darwin").Installed {
		t.Error("DetectInstalled")
	}
	if DetectInstalled(Descriptor{Binaries: []string{"no-such-binary-xyz"}}, "linux").Installed {
		t.Error("false install")
	}
}
