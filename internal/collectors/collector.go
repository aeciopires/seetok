// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package collectors defines the brick contract every harness collector
// implements (plan 5.5, 7.2). The core never names a specific harness.
package collectors

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/aeciopires/seetok/internal/model"
)

// Skip reasons (closed enum, used as metric label and in doctor).
const (
	SkipMalformedJSON      = "malformed_json"
	SkipTruncatedLine      = "truncated_line"
	SkipUnknownFormat      = "unknown_format"
	SkipMissingUsage       = "missing_usage"
	SkipMissingModel       = "missing_model"
	SkipMissingTimestamp   = "missing_timestamp"
	SkipMissingID          = "missing_id"
	SkipInvalidValue       = "invalid_value"
	SkipSynthetic          = "synthetic"
	SkipUnsupportedProvide = "unsupported_provider"
	SkipTooLarge           = "too_large"
	SkipPanicRecovered     = "panic_recovered"
	CountFallbackKey       = "fallback_key" // counted, not skipped
	CountReasoningUnverif  = "reasoning_semantics_unverified"
)

// SkipReasons lists every reason (docs and metrics golden test).
var SkipReasons = []string{
	SkipMalformedJSON, SkipTruncatedLine, SkipUnknownFormat, SkipMissingUsage, SkipMissingModel,
	SkipMissingTimestamp, SkipMissingID, SkipInvalidValue, SkipSynthetic, SkipUnsupportedProvide,
	SkipTooLarge, SkipPanicRecovered, CountFallbackKey, CountReasoningUnverif,
}

// MaxTokenValue is the largest accepted count per field (plan 7.2).
const MaxTokenValue = 1_000_000_000

// Capability names used by widgets (plan 5.5).
const (
	CapCacheTokens  = "cache_tokens"
	CapBillable     = "billable"
	CapReportedCost = "reported_cost"
	CapReasoning    = "reasoning"
	CapContextPeak  = "context_peak"
)

// Descriptor is the pure-data description of a brick.
type Descriptor struct {
	ID           string                        `json:"id"`
	Order        int                           `json:"-"`     // display order (lower first); ties by id
	Short        string                        `json:"short"` // flag/env name: --<short>-path, SEETOK_<SHORT>_PATHS
	DisplayName  string                        `json:"name"`
	Vendor       string                        `json:"vendor"`
	IconSVG      string                        `json:"icon"` // SVG path data drawn for seetok (no vendor logo)
	DocsURL      string                        `json:"docs_url"`
	UpstreamURL  string                        `json:"upstream_url"`
	DefaultPaths map[string][]string           `json:"-"` // GOOS -> templates (~, $VAR)
	PathEnv      []string                      `json:"path_env,omitempty"`
	Binaries     []string                      `json:"-"`
	AppBundles   []string                      `json:"-"` // macOS app bundles
	Capabilities []string                      `json:"capabilities"`
	Notice       string                        `json:"notice,omitempty"` // shown on every view that includes the tool
	EmptyStates  map[model.SourceStatus]string `json:"empty_states"`
}

// Has reports whether the brick declares a capability.
func (d Descriptor) Has(c string) bool {
	for _, x := range d.Capabilities {
		if x == c {
			return true
		}
	}
	return false
}

// PathSpec is a candidate source path and where it came from.
type PathSpec struct {
	Path   string
	Origin model.SourceOrigin
}

// SourceConfig is what Discover receives.
type SourceConfig struct {
	DefaultPaths bool
	Paths        []PathSpec // custom paths (config, env or flag)
	Home         string
	Env          func(string) string
	GOOS         string
}

// Checkpoints are the stored checkpoints of one source, by file id.
type Checkpoints map[string]model.SourceFile

// Sink receives the output of Collect. A checkpoint must be emitted only after
// every event of the data it covers, so it never advances past uncommitted data.
type Sink interface {
	Event(model.UsageEvent) error
	Checkpoint(model.SourceFile) error
}

// InstallInfo reports whether the tool itself seems installed.
type InstallInfo struct {
	Installed bool   `json:"installed"`
	Evidence  string `json:"evidence,omitempty"` // "binary in PATH", "data directory", "app bundle"
}

// Collector is the brick interface.
type Collector interface {
	Descriptor() Descriptor
	// Discover resolves candidate sources (defaults + custom paths) and their status.
	Discover(ctx context.Context, cfg SourceConfig) ([]model.Source, error)
	// Collect reads changed data of one source after its checkpoints and emits
	// events. A bad record is never an error: it is skipped and counted.
	Collect(ctx context.Context, src model.Source, cp Checkpoints, sink Sink) (model.SourceStats, error)
	// Installed reports whether the tool seems installed (binary, app bundle).
	Installed(ctx context.Context, cfg SourceConfig) InstallInfo
}

// ExpandTemplate expands ~, $HOME-like variables in a path template. It returns
// "" when a referenced variable is unset (the template does not apply).
func ExpandTemplate(t, home string, env func(string) string) string {
	missing := false
	out := os.Expand(t, func(k string) string {
		v := env(k)
		if v == "" {
			missing = true
		}
		return v
	})
	if missing {
		return ""
	}
	if out == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(out, "~/"); ok {
		if home == "" {
			return ""
		}
		out = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(out) {
		return ""
	}
	return filepath.Clean(out)
}

// CandidatePaths returns the default paths of a descriptor (when enabled)
// followed by the custom paths, deduplicated by cleaned path.
func CandidatePaths(d Descriptor, cfg SourceConfig) []PathSpec {
	goos := cfg.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	seen := map[string]bool{}
	var out []PathSpec
	add := func(p string, o model.SourceOrigin) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, PathSpec{Path: p, Origin: o})
	}
	for _, c := range cfg.Paths {
		add(filepath.Clean(c.Path), c.Origin)
	}
	if cfg.DefaultPaths {
		for _, t := range d.DefaultPaths[goos] {
			add(ExpandTemplate(t, cfg.Home, cfg.Env), model.OriginDefault)
		}
	}
	return out
}

// DetectInstalled checks binaries in PATH and app bundles.
func DetectInstalled(d Descriptor, goos string) InstallInfo {
	for _, b := range d.Binaries {
		if _, err := exec.LookPath(b); err == nil {
			return InstallInfo{Installed: true, Evidence: "binary in PATH"}
		}
	}
	if goos == "darwin" {
		for _, a := range d.AppBundles {
			if st, err := os.Stat(a); err == nil && st.IsDir() {
				return InstallInfo{Installed: true, Evidence: "app bundle"}
			}
		}
	}
	return InstallInfo{}
}

// StatusFromError maps a filesystem error to a source status.
func StatusFromError(err error) model.SourceStatus {
	switch {
	case err == nil:
		return model.SourceOK
	case errors.Is(err, fs.ErrPermission):
		return model.SourcePermissionDenied
	case errors.Is(err, fs.ErrNotExist):
		return model.SourceNotInstalled
	}
	return model.SourceError
}

// ValidTokens reports whether every count is within [0, MaxTokenValue].
func ValidTokens(vals ...int64) bool {
	for _, v := range vals {
		if v < 0 || v > MaxTokenValue {
			return false
		}
	}
	return true
}

// RecoverRecord runs fn and converts a panic into the panic_recovered skip
// reason. The panic value is never logged (it might quote input).
func RecoverRecord(stats *model.SourceStats, fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			stats.Skip(SkipPanicRecovered)
			panicked = true
		}
	}()
	fn()
	return false
}
