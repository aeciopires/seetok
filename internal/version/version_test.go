// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package version

import (
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	old := Version
	Version, Commit, BuildDate = "1.0.0", "abc", "2026-12-06T00:00:00Z"
	defer func() { Version, Commit, BuildDate = old, "", "" }()
	i := Get()
	if i.Version != "1.0.0" || i.Commit != "abc" || i.License != "GPL-3.0-only" || i.SourceURL == "" {
		t.Fatal(i)
	}
	if Short() != "seetok 1.0.0" || !strings.HasPrefix(UserAgent(), "seetok/1.0.0 (+https://github.com/aeciopires/seetok)") {
		t.Fatal(Short(), UserAgent())
	}
	Version, Commit, BuildDate = "", "", ""
	if Get().Version == "" || Get().Commit == "" {
		t.Fatal("fallbacks")
	}
}
