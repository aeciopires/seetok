// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package privacy holds the hard-coded output rules of plan 7.6: how project
// paths are displayed and the canary marker used by the privacy test suite.
package privacy

import (
	"path/filepath"
	"strings"
)

// Project display modes (decision D7).
const (
	ModeHash     = "hash"
	ModeBasename = "basename"
	ModeFull     = "full"
)

// CanaryPrefix marks every text field of the canary fixtures. No output may
// ever contain it.
const CanaryPrefix = "SEETOK_CANARY_"

// UnknownProject is the display name of events without a working directory.
const UnknownProject = "(unknown project)"

// ProjectName returns the display name of a project. An alias always wins.
func ProjectName(id, path, mode string, aliases map[string]string) string {
	if a, ok := aliases[filepath.Clean(path)]; ok && path != "" {
		return a
	}
	if id == "" || id == "unknown" {
		return UnknownProject
	}
	switch mode {
	case ModeFull:
		if path != "" {
			return path
		}
	case ModeBasename:
		if b := filepath.Base(path); path != "" && b != "/" && b != "." {
			return b
		}
	}
	return "project-" + id[:min(8, len(id))]
}

// LooksLikeAbsPath reports whether s contains something that looks like an
// absolute Unix path or a home directory (used by output tests).
func LooksLikeAbsPath(s, home string) bool {
	if home != "" && home != "/" && strings.Contains(s, home) {
		return true
	}
	for _, p := range []string{"/home/", "/Users/", "/root/"} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}
