// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package config merges defaults, seetok.yaml, SEETOK_* environment variables
// and command-line flags (precedence: flags > env > file > defaults).
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

// Defaults.
const (
	DefaultListen          = "127.0.0.1:8742"
	DefaultRefreshInterval = 5 * time.Minute
	MinRefreshInterval     = 10 * time.Second
	DefaultPriceRefresh    = 720 * time.Hour
	DefaultFXRefresh       = 6 * time.Hour
	DefaultMaxRequests     = 32
)

// SourceConfig is the per-tool section sources.<id>.
type SourceConfig struct {
	Enabled      *bool    `yaml:"enabled,omitempty"`
	DefaultPaths *bool    `yaml:"default_paths,omitempty"`
	Paths        []string `yaml:"paths,omitempty"`
}

// UserRate is a user-provided exchange rate.
type UserRate struct {
	PerUSD string `yaml:"per_usd"`
	AsOf   string `yaml:"as_of,omitempty"`
}

// File is the schema of seetok.yaml. Unknown keys are rejected.
type File struct {
	DataDir         string                  `yaml:"data_dir,omitempty"`
	Timezone        string                  `yaml:"timezone,omitempty"`
	WeekStart       string                  `yaml:"week_start,omitempty"`
	Network         string                  `yaml:"network,omitempty"`
	RefreshInterval string                  `yaml:"refresh_interval,omitempty"`
	Listen          string                  `yaml:"listen,omitempty"`
	LogLevel        string                  `yaml:"log_level,omitempty"`
	LogFormat       string                  `yaml:"log_format,omitempty"`
	LogFile         string                  `yaml:"log_file,omitempty"`
	Currency        *CurrencySection        `yaml:"currency,omitempty"`
	Pricing         *PricingSection         `yaml:"pricing,omitempty"`
	Sources         map[string]SourceConfig `yaml:"sources,omitempty"`
	Projects        *ProjectsSection        `yaml:"projects,omitempty"`
	Export          *ExportSection          `yaml:"export,omitempty"`
	Catalog         *CatalogSection         `yaml:"catalog,omitempty"`
}

// CurrencySection is currency.*.
type CurrencySection struct {
	Display           string              `yaml:"display,omitempty"`
	FXRefreshInterval string              `yaml:"fx_refresh_interval,omitempty"`
	Rates             map[string]UserRate `yaml:"rates,omitempty"`
}

// PricingSection is pricing.*.
type PricingSection struct {
	RefreshInterval string `yaml:"refresh_interval,omitempty"`
}

// ProjectsSection is projects.*.
type ProjectsSection struct {
	Display string            `yaml:"display,omitempty"`
	Aliases map[string]string `yaml:"aliases,omitempty"`
}

// ExportSection is export.*.
type ExportSection struct {
	ProjectNames string `yaml:"project_names,omitempty"`
}

// CatalogSection is catalog.*.
type CatalogSection struct {
	Retention string `yaml:"retention,omitempty"`
}

// Config is the effective configuration.
type Config struct {
	ConfigFile         string
	DataDir            string
	Catalog            string
	Timezone           *time.Location
	TimezoneName       string
	WeekStart          time.Weekday
	Offline            bool
	RefreshInterval    time.Duration
	Listen             string
	ListenExplicit     bool
	LogLevel           string
	LogFormat          string
	LogFile            string
	LogFileSet         bool // LogFile came from a flag, the environment or the config file
	Quiet              bool
	Foreground         bool // default run: stay attached to the terminal
	Currency           string
	FXRefreshInterval  time.Duration
	UserRates          map[string]UserRate
	PriceRefresh       time.Duration
	Tools              []string // enabled tool ids, in registry order
	NoDefaultPaths     bool
	Sources            map[string]ToolSources
	ServerProjectNames string
	ExportProjectNames string
	Aliases            map[string]string
	Retention          time.Duration
	MetricsListen      string
	MaxRequests        int
	TokenFile          string
	ParseWorkers       int
	AllowedHosts       []string
}

// ToolSources is the effective path configuration of one tool.
type ToolSources struct {
	Enabled      bool
	DefaultPaths bool
	Paths        []string
	PathsOrigin  string // config | env | flag
}

// Flags carries the command-line values that were explicitly set.
// A nil pointer means "not set".
type Flags struct {
	ConfigFile      *string
	DataDir         *string
	Catalog         *string
	LogLevel        *string
	LogFormat       *string
	LogFile         *string
	Quiet           *bool
	Foreground      *bool
	Timezone        *string
	Currency        *string
	Offline         *bool
	Tools           *[]string
	NoDefaultPaths  *bool
	ToolPaths       map[string][]string // tool id -> repeated --<id>-path values
	Listen          *string
	RefreshInterval *time.Duration
	MetricsListen   *string
	MaxRequests     *int
	ProjectNames    *string
	TokenFile       *string
	ParseWorkers    *int
	AllowedHosts    *[]string
}

// ToolRef names a registered brick: its stable id and the short name used in
// flags and environment variables (--claude-path, SEETOK_CLAUDE_PATHS).
type ToolRef struct {
	ID    string
	Short string
}

func toolIDs(tools []ToolRef) []string {
	ids := make([]string, len(tools))
	for i, t := range tools {
		ids[i] = t.ID
	}
	return ids
}

// Env abstracts os.Getenv for tests.
type Env func(string) string

// Platform paths.

// DefaultConfigDir returns the seetok config directory for the OS.
func DefaultConfigDir(goos, home string, env Env) string {
	if goos == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "seetok")
	}
	if x := env("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(x, "seetok")
	}
	return filepath.Join(home, ".config", "seetok")
}

// DefaultLogLevel logs errors only; the dashboard URL is printed regardless.
const DefaultLogLevel = "error"

// DefaultLogFile is where seetok logs on a host unless --log-file,
// SEETOK_LOG_FILE or log_file says otherwise (in a container: stdout).
const DefaultLogFile = "/tmp/seetok.log"

// DefaultDataDir is $HOME/seetok on every supported OS (plan 0.1, 2026-12-06).
func DefaultDataDir(home string) string { return filepath.Join(home, "seetok") }

// Load builds the effective configuration. tools is the list of registered
// brick ids (registry order).
func Load(f Flags, env Env, tools []ToolRef) (*Config, error) {
	home, _ := os.UserHomeDir()
	return load(f, env, tools, runtime.GOOS, home, os.Getuid())
}

func load(f Flags, env Env, refs []ToolRef, goos, home string, uid int) (*Config, error) {
	tools := toolIDs(refs)
	cfgPath := filepath.Join(DefaultConfigDir(goos, home, env), "seetok.yaml")
	explicitCfg := false
	if v := env("SEETOK_CONFIG"); v != "" {
		cfgPath, explicitCfg = v, true
	}
	if f.ConfigFile != nil {
		cfgPath, explicitCfg = *f.ConfigFile, true
	}
	var file File
	data, err := os.ReadFile(cfgPath)
	switch {
	case err == nil:
		if file, err = ParseFile(data, tools); err != nil {
			return nil, fmt.Errorf("config %s: %w", cfgPath, err)
		}
	case errors.Is(err, os.ErrNotExist) && !explicitCfg:
		cfgPath = ""
	default:
		return nil, fmt.Errorf("config: %w", err)
	}

	c := &Config{
		ConfigFile:         cfgPath,
		DataDir:            DefaultDataDir(home),
		Listen:             DefaultListen,
		RefreshInterval:    DefaultRefreshInterval,
		LogLevel:           DefaultLogLevel,
		LogFile:            DefaultLogFile,
		LogFormat:          "json",
		Currency:           "USD",
		FXRefreshInterval:  DefaultFXRefresh,
		PriceRefresh:       DefaultPriceRefresh,
		ServerProjectNames: "basename",
		ExportProjectNames: "hash",
		WeekStart:          time.Monday,
		MaxRequests:        DefaultMaxRequests,
		ParseWorkers:       min(8, runtime.NumCPU()),
		Sources:            map[string]ToolSources{},
		Aliases:            map[string]string{},
		UserRates:          map[string]UserRate{},
	}
	tzName := ""

	// Layer 1: file.
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&c.DataDir, expandHome(file.DataDir, home))
	set(&tzName, file.Timezone)
	set(&c.Listen, file.Listen)
	if file.Listen != "" {
		c.ListenExplicit = true
	}
	set(&c.LogLevel, file.LogLevel)
	set(&c.LogFormat, file.LogFormat)
	if file.LogFile != "" {
		c.LogFile, c.LogFileSet = expandHome(file.LogFile, home), true
	}
	switch file.Network {
	case "", "on":
	case "off":
		c.Offline = true
	default:
		return nil, fmt.Errorf("network: must be on or off, got %q", file.Network)
	}
	if file.WeekStart != "" {
		ws, err := parseWeekStart(file.WeekStart)
		if err != nil {
			return nil, err
		}
		c.WeekStart = ws
	}
	if file.RefreshInterval != "" {
		if c.RefreshInterval, err = parseRefresh(file.RefreshInterval); err != nil {
			return nil, err
		}
	}
	if s := file.Currency; s != nil {
		set(&c.Currency, s.Display)
		if s.FXRefreshInterval != "" {
			if c.FXRefreshInterval, err = ParseDuration(s.FXRefreshInterval); err != nil {
				return nil, fmt.Errorf("currency.fx_refresh_interval: %w", err)
			}
		}
		for k, v := range s.Rates {
			c.UserRates[strings.ToUpper(k)] = v
		}
	}
	if s := file.Pricing; s != nil && s.RefreshInterval != "" {
		if c.PriceRefresh, err = ParseDuration(s.RefreshInterval); err != nil {
			return nil, fmt.Errorf("pricing.refresh_interval: %w", err)
		}
	}
	if s := file.Projects; s != nil {
		set(&c.ServerProjectNames, s.Display)
		for k, v := range s.Aliases {
			c.Aliases[filepath.Clean(expandHome(k, home))] = v
		}
	}
	if s := file.Export; s != nil {
		set(&c.ExportProjectNames, s.ProjectNames)
	}
	if s := file.Catalog; s != nil && s.Retention != "" {
		if c.Retention, err = ParseDuration(s.Retention); err != nil {
			return nil, fmt.Errorf("catalog.retention: %w", err)
		}
	}
	enabled := slices.Clone(tools)
	for _, id := range tools {
		ts := ToolSources{Enabled: true, DefaultPaths: true}
		if sc, ok := file.Sources[id]; ok {
			if sc.Enabled != nil {
				ts.Enabled = *sc.Enabled
			}
			if sc.DefaultPaths != nil {
				ts.DefaultPaths = *sc.DefaultPaths
			}
			if len(sc.Paths) > 0 {
				ts.Paths = expandAll(sc.Paths, home)
				ts.PathsOrigin = "config"
			}
		}
		c.Sources[id] = ts
	}

	// Layer 2: environment.
	set(&c.DataDir, expandHome(env("SEETOK_DATA_DIR"), home))
	set(&c.Catalog, expandHome(env("SEETOK_CATALOG"), home))
	set(&tzName, env("SEETOK_TIMEZONE"))
	if v := env("SEETOK_LISTEN"); v != "" {
		c.Listen, c.ListenExplicit = v, true
	}
	set(&c.LogLevel, env("SEETOK_LOG_LEVEL"))
	if v := env("SEETOK_LOG_FILE"); v != "" {
		c.LogFile, c.LogFileSet = expandHome(v, home), true
	}
	set(&c.LogFormat, env("SEETOK_LOG_FORMAT"))
	set(&c.Currency, env("SEETOK_CURRENCY"))
	set(&c.TokenFile, expandHome(env("SEETOK_TOKEN_FILE"), home))
	if v := env("SEETOK_FOREGROUND"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("SEETOK_FOREGROUND: %w", err)
		}
		c.Foreground = b
	}
	if v := env("SEETOK_OFFLINE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("SEETOK_OFFLINE: %w", err)
		}
		c.Offline = b
	}
	if v := env("SEETOK_REFRESH_INTERVAL"); v != "" {
		if c.RefreshInterval, err = parseRefresh(v); err != nil {
			return nil, err
		}
	}
	if v := env("SEETOK_TOOLS"); v != "" {
		enabled = splitList(v)
	}
	if v := env("SEETOK_NO_DEFAULT_PATHS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("SEETOK_NO_DEFAULT_PATHS: %w", err)
		}
		c.NoDefaultPaths = b
	}
	for _, t := range refs {
		if v := env(EnvPathsVar(t.Short)); v != "" {
			id := t.ID
			ts := c.Sources[id]
			ts.Paths = expandAll(filepath.SplitList(v), home)
			ts.PathsOrigin = "env"
			c.Sources[id] = ts
		}
	}

	// Layer 3: flags.
	if f.DataDir != nil {
		c.DataDir = expandHome(*f.DataDir, home)
	}
	if f.Catalog != nil {
		c.Catalog = expandHome(*f.Catalog, home)
	}
	if f.Timezone != nil {
		tzName = *f.Timezone
	}
	if f.Listen != nil {
		c.Listen, c.ListenExplicit = *f.Listen, true
	}
	if f.LogLevel != nil {
		c.LogLevel = *f.LogLevel
	}
	if f.LogFormat != nil {
		c.LogFormat = *f.LogFormat
	}
	if f.LogFile != nil && *f.LogFile != "" {
		c.LogFile, c.LogFileSet = *f.LogFile, true
	}
	if f.Quiet != nil {
		c.Quiet = *f.Quiet
	}
	if f.Foreground != nil {
		c.Foreground = *f.Foreground
	}
	if f.Currency != nil {
		c.Currency = *f.Currency
	}
	if f.Offline != nil {
		c.Offline = *f.Offline
	}
	if f.RefreshInterval != nil {
		c.RefreshInterval = *f.RefreshInterval
	}
	if f.MetricsListen != nil {
		c.MetricsListen = *f.MetricsListen
	}
	if f.MaxRequests != nil {
		c.MaxRequests = *f.MaxRequests
	}
	if f.ProjectNames != nil {
		c.ServerProjectNames = *f.ProjectNames
		c.ExportProjectNames = *f.ProjectNames
	}
	if f.TokenFile != nil {
		c.TokenFile = expandHome(*f.TokenFile, home)
	}
	if f.ParseWorkers != nil {
		c.ParseWorkers = *f.ParseWorkers
	}
	if f.AllowedHosts != nil {
		c.AllowedHosts = *f.AllowedHosts
	}
	if f.Tools != nil {
		enabled = slices.Clone(*f.Tools)
	}
	if f.NoDefaultPaths != nil {
		c.NoDefaultPaths = *f.NoDefaultPaths
	}
	for id, paths := range f.ToolPaths {
		if len(paths) == 0 {
			continue
		}
		ts := c.Sources[id]
		ts.Paths = expandAll(paths, home)
		ts.PathsOrigin = "flag"
		c.Sources[id] = ts
	}

	// Derived values and validation.
	if c.Catalog == "" {
		c.Catalog = filepath.Join(c.DataDir, "catalog.db")
	}
	if tzName == "" {
		c.Timezone, c.TimezoneName = time.Local, "Local"
		if z := env("TZ"); z != "" {
			c.TimezoneName = z
		}
	} else {
		loc, err := time.LoadLocation(tzName)
		if err != nil {
			return nil, fmt.Errorf("timezone %q: %w", tzName, err)
		}
		c.Timezone, c.TimezoneName = loc, tzName
	}
	if c.RefreshInterval != 0 && c.RefreshInterval < MinRefreshInterval {
		return nil, fmt.Errorf("refresh interval must be 0 or at least %s", MinRefreshInterval)
	}
	c.Currency = strings.ToUpper(c.Currency)
	if !regexp.MustCompile(`^[A-Z]{3}$`).MatchString(c.Currency) {
		return nil, fmt.Errorf("currency %q is not an ISO 4217 code", c.Currency)
	}
	for _, m := range []string{c.ServerProjectNames, c.ExportProjectNames} {
		if !slices.Contains([]string{"hash", "basename", "full"}, m) {
			return nil, fmt.Errorf("project names mode %q: must be hash, basename or full", m)
		}
	}
	if !slices.Contains([]string{"debug", "info", "warn", "error"}, c.LogLevel) {
		return nil, fmt.Errorf("log level %q: must be debug, info, warn or error", c.LogLevel)
	}
	if !slices.Contains([]string{"json", "text"}, c.LogFormat) {
		return nil, fmt.Errorf("log format %q: must be json or text", c.LogFormat)
	}
	if c.MaxRequests < 1 {
		return nil, errors.New("max concurrent requests must be >= 1")
	}
	if c.ParseWorkers < 1 {
		c.ParseWorkers = 1
	}
	for _, id := range enabled {
		if !slices.Contains(tools, id) {
			return nil, fmt.Errorf("unknown tool %q (available: %s)", id, strings.Join(tools, ", "))
		}
	}
	for _, id := range tools {
		ts := c.Sources[id]
		ts.Enabled = ts.Enabled && slices.Contains(enabled, id)
		if c.NoDefaultPaths {
			ts.DefaultPaths = false
		}
		c.Sources[id] = ts
		if ts.Enabled {
			c.Tools = append(c.Tools, id)
		}
	}
	return c, nil
}

// EnvPathsVar returns the env var holding custom paths of a tool from its
// short name ("claude" -> SEETOK_CLAUDE_PATHS).
func EnvPathsVar(short string) string {
	return "SEETOK_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(short)) + "_PATHS"
}

var credentialKey = regexp.MustCompile(`(?i)(token|secret|password|passwd|api[_-]?key|cookie|credential|auth)`)

// ParseFile parses seetok.yaml strictly. Credential-like keys are rejected
// with a specific message (seetok never uses credentials).
func ParseFile(data []byte, tools []string) (File, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return File{}, err
	}
	if k := findCredentialKey(raw, ""); k != "" {
		return File{}, fmt.Errorf("key %q looks like a credential: seetok never reads, stores or sends credentials", k)
	}
	var f File
	if err := yaml.UnmarshalWithOptions(data, &f, yaml.Strict(), yaml.DisallowUnknownField()); err != nil {
		return File{}, err
	}
	for id := range f.Sources {
		if tools != nil && !slices.Contains(tools, id) {
			return File{}, fmt.Errorf("sources.%s: unknown tool (available: %s)", id, strings.Join(tools, ", "))
		}
	}
	return f, nil
}

func findCredentialKey(v any, prefix string) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	for k, val := range m {
		path := strings.TrimPrefix(prefix+"."+k, ".")
		if path == "projects.aliases" {
			continue // keys are user paths
		}
		if credentialKey.MatchString(k) {
			return path
		}
		if r := findCredentialKey(val, path); r != "" {
			return r
		}
	}
	return ""
}

// ParseDuration accepts Go durations plus a "d" (days) suffix ("730d").
func ParseDuration(s string) (time.Duration, error) {
	if n, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("negative duration %q", s)
	}
	return d, nil
}

func parseRefresh(s string) (time.Duration, error) {
	if s == "0" {
		return 0, nil
	}
	d, err := ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("refresh interval: %w", err)
	}
	return d, nil
}

func parseWeekStart(s string) (time.Weekday, error) {
	switch strings.ToLower(s) {
	case "monday":
		return time.Monday, nil
	case "sunday":
		return time.Sunday, nil
	}
	return 0, fmt.Errorf("week_start: must be monday or sunday, got %q", s)
}

func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}

func expandAll(ps []string, home string) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, expandHome(p, home))
		}
	}
	return out
}
