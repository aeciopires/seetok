// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package version exposes the build information injected with -ldflags.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Values injected at build time with
// -ldflags "-X github.com/aeciopires/seetok/internal/version.Version=..."
var (
	Version   = ""
	Commit    = ""
	BuildDate = ""
)

const (
	// License is the SPDX identifier of seetok.
	License = "GPL-3.0-only"
	// SourceURL is the corresponding source of every build.
	SourceURL = "https://github.com/aeciopires/seetok"
)

// Info is the full build description (seetok version --json, /api/v1/version).
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	License   string `json:"license"`
	SourceURL string `json:"source_url"`
}

// Get returns the build information. Builds made with `go install` have no
// ldflags: the module version from the build info is used, else "dev".
func Get() Info {
	info := Info{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		License:   License,
		SourceURL: SourceURL,
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if info.Version == "" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			info.Version = bi.Main.Version
		}
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if info.Commit == "" {
					info.Commit = s.Value
				}
			case "vcs.time":
				if info.BuildDate == "" {
					info.BuildDate = s.Value
				}
			}
		}
	}
	if info.Version == "" {
		info.Version = "dev"
	}
	if info.Commit == "" {
		info.Commit = "unknown"
	}
	if info.BuildDate == "" {
		info.BuildDate = "unknown"
	}
	return info
}

// Short returns "seetok <version>" (seetok -v / --version).
func Short() string { return "seetok " + Get().Version }

// UserAgent is sent on the few allowed outbound requests. It carries no user data.
func UserAgent() string {
	return fmt.Sprintf("seetok/%s (+%s)", Get().Version, SourceURL)
}
