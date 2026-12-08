// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var refs = []ToolRef{{"claude-code", "claude"}, {"opencode", "opencode"}, {"cursor", "cursor"}}

func env(m map[string]string) Env { return func(k string) string { return m[k] } }

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "seetok.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaults(t *testing.T) {
	c, err := load(Flags{}, env(nil), refs, "linux", "/home/u", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if c.DataDir != "/home/u/seetok" || c.Catalog != "/home/u/seetok/catalog.db" {
		t.Errorf("data dir %q catalog %q", c.DataDir, c.Catalog)
	}
	if c.Listen != DefaultListen || c.RefreshInterval != DefaultRefreshInterval || c.LogLevel != "error" || c.LogFile != "/tmp/seetok.log" || c.LogFileSet || c.Foreground || c.Currency != "USD" || c.Offline {
		t.Errorf("defaults: %+v", c)
	}
	if c.ServerProjectNames != "basename" || c.ExportProjectNames != "hash" {
		t.Error("project name defaults (D7)")
	}
	if strings.Join(c.Tools, ",") != "claude-code,opencode,cursor" {
		t.Errorf("tools %v", c.Tools)
	}
}

func TestPrecedence(t *testing.T) {
	cfg := writeCfg(t, "data_dir: /from/file\nlisten: 127.0.0.1:1111\ncurrency:\n  display: EUR\nrefresh_interval: 2m\nsources:\n  claude-code:\n    paths: [/file/claude]\n")
	cases := []struct {
		name  string
		flags Flags
		env   map[string]string
		check func(*Config) string
	}{
		{"file", Flags{ConfigFile: &cfg}, nil, func(c *Config) string {
			if c.DataDir != "/from/file" || c.Listen != "127.0.0.1:1111" || c.Currency != "EUR" || c.RefreshInterval != 2*time.Minute {
				return "file values not applied"
			}
			if p := c.Sources["claude-code"]; len(p.Paths) != 1 || p.PathsOrigin != "config" {
				return "config paths"
			}
			return ""
		}},
		{"env over file", Flags{ConfigFile: &cfg}, map[string]string{"SEETOK_DATA_DIR": "/from/env", "SEETOK_CURRENCY": "brl", "SEETOK_CLAUDE_PATHS": "/e1:/e2"}, func(c *Config) string {
			if c.DataDir != "/from/env" || c.Currency != "BRL" {
				return "env not applied"
			}
			if p := c.Sources["claude-code"]; strings.Join(p.Paths, ",") != "/e1,/e2" || p.PathsOrigin != "env" {
				return "env paths must replace config paths"
			}
			return ""
		}},
		{"flag over env", Flags{ConfigFile: &cfg, DataDir: new("/from/flag"), ToolPaths: map[string][]string{"claude-code": {"/f"}}},
			map[string]string{"SEETOK_DATA_DIR": "/from/env", "SEETOK_CLAUDE_PATHS": "/e1"}, func(c *Config) string {
				if c.DataDir != "/from/flag" {
					return "flag not applied"
				}
				if p := c.Sources["claude-code"]; strings.Join(p.Paths, ",") != "/f" || p.PathsOrigin != "flag" {
					return "flag paths"
				}
				return ""
			}},
		{"offline env", Flags{}, map[string]string{"SEETOK_OFFLINE": "1"}, func(c *Config) string {
			if !c.Offline {
				return "offline"
			}
			return ""
		}},
		{"tools list replaced", Flags{Tools: &[]string{"cursor"}}, map[string]string{"SEETOK_TOOLS": "opencode"}, func(c *Config) string {
			if strings.Join(c.Tools, ",") != "cursor" {
				return "tools: " + strings.Join(c.Tools, ",")
			}
			return ""
		}},
		{"no default paths", Flags{NoDefaultPaths: new(true)}, nil, func(c *Config) string {
			if c.Sources["opencode"].DefaultPaths {
				return "default paths still enabled"
			}
			return ""
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := load(tc.flags, env(tc.env), refs, "linux", "/home/u", 1000)
			if err != nil {
				t.Fatal(err)
			}
			if msg := tc.check(c); msg != "" {
				t.Error(msg)
			}
		})
	}
}

// TestLogFilePrecedence: flag > SEETOK_LOG_FILE > log_file > /tmp/seetok.log.
func TestLogFilePrecedence(t *testing.T) {
	cfg := writeCfg(t, "log_file: ~/logs/from-file.log\n")
	cases := []struct {
		name  string
		flags Flags
		env   map[string]string
		want  string
	}{
		{"default", Flags{}, nil, DefaultLogFile},
		{"file", Flags{ConfigFile: &cfg}, nil, "/home/u/logs/from-file.log"},
		{"env over file", Flags{ConfigFile: &cfg}, map[string]string{"SEETOK_LOG_FILE": "/from/env.log"}, "/from/env.log"},
		{"flag over env", Flags{ConfigFile: &cfg, LogFile: new("/from/flag.log")}, map[string]string{"SEETOK_LOG_FILE": "/from/env.log"}, "/from/flag.log"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := load(tc.flags, env(tc.env), refs, "linux", "/home/u", 1000)
			if err != nil {
				t.Fatal(err)
			}
			if c.LogFile != tc.want || c.LogFileSet != (tc.name != "default") {
				t.Errorf("log file %q set=%v, want %q", c.LogFile, c.LogFileSet, tc.want)
			}
		})
	}
}

func TestRejects(t *testing.T) {
	bad := map[string]string{
		"unknown key":      "colour: red\n",
		"credential key":   "sources:\n  cursor:\n    token: abc\n",
		"api_key":          "api_key: x\n",
		"unknown tool":     "sources:\n  codex:\n    enabled: true\n",
		"bad network":      "network: maybe\n",
		"bad week start":   "week_start: friday\n",
		"bad refresh":      "refresh_interval: 5s\n",
		"bad project mode": "projects:\n  display: secret\n",
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			p := writeCfg(t, body)
			if _, err := load(Flags{ConfigFile: &p}, env(nil), refs, "linux", "/home/u", 1); err == nil {
				t.Errorf("accepted %q", body)
			}
		})
	}
	if _, err := load(Flags{Timezone: new("Mars/Olympus")}, env(nil), refs, "linux", "/h", 1); err == nil {
		t.Error("invalid timezone accepted")
	}
	if _, err := load(Flags{Tools: &[]string{"codex"}}, env(nil), refs, "linux", "/h", 1); err == nil {
		t.Error("unknown --tools accepted")
	}
	if _, err := load(Flags{Currency: new("reais")}, env(nil), refs, "linux", "/h", 1); err == nil {
		t.Error("invalid currency accepted")
	}
	if _, err := load(Flags{RefreshInterval: new(0 * time.Second)}, env(nil), refs, "linux", "/h", 1); err != nil {
		t.Errorf("refresh 0 (manual) rejected: %v", err)
	}
}

func TestAliasesNotCredentialChecked(t *testing.T) {
	p := writeCfg(t, "projects:\n  aliases:\n    /home/u/token-service: tokens\n")
	c, err := load(Flags{ConfigFile: &p}, env(nil), refs, "linux", "/home/u", 1)
	if err != nil {
		t.Fatal(err)
	}
	if c.Aliases["/home/u/token-service"] != "tokens" {
		t.Errorf("aliases %v", c.Aliases)
	}
}

func TestPlatformPaths(t *testing.T) {
	if got := DefaultConfigDir("darwin", "/Users/u", env(nil)); got != "/Users/u/Library/Application Support/seetok" {
		t.Error(got)
	}
	if got := DefaultConfigDir("linux", "/home/u", env(map[string]string{"XDG_CONFIG_HOME": "/x"})); got != "/x/seetok" {
		t.Error(got)
	}
	if got := DefaultConfigDir("linux", "/home/u", env(nil)); got != "/home/u/.config/seetok" {
		t.Error(got)
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"730d": 730 * 24 * time.Hour, "6h": 6 * time.Hour, "720h": 720 * time.Hour} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("%s = %v %v", in, got, err)
		}
	}
	if _, err := ParseDuration("-1d"); err == nil {
		t.Error("negative accepted")
	}
}

func TestExampleFileIsValid(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	p := filepath.Join(filepath.Dir(file), "..", "..", "docs", "examples", "seetok.yaml")
	if _, err := os.Stat(p); err != nil {
		t.Skip("docs/examples/seetok.yaml not present")
	}
	if _, err := load(Flags{ConfigFile: &p}, env(nil), refs, "linux", "/home/me", 1000); err != nil {
		t.Fatalf("example config invalid: %v", err)
	}
}

func TestSmallHelpers(t *testing.T) {
	if ws, err := parseWeekStart("Sunday"); err != nil || ws != time.Sunday {
		t.Error("sunday")
	}
	if expandHome("~", "/h") != "/h" || expandHome("~/x", "/h") != "/h/x" || expandHome("/a", "/h") != "/a" {
		t.Error("expandHome")
	}
	if d, err := parseRefresh("0"); err != nil || d != 0 {
		t.Error("refresh 0")
	}
	if _, err := parseRefresh("soon"); err == nil {
		t.Error("bad refresh")
	}
	p := writeCfg(t, "week_start: sunday\nnetwork: off\ntimezone: America/Sao_Paulo\ncurrency:\n  rates:\n    brl: {per_usd: \"5.4\"}\n  fx_refresh_interval: 1h\npricing:\n  refresh_interval: 48h\ncatalog:\n  retention: 730d\nexport:\n  project_names: basename\n")
	c, err := load(Flags{ConfigFile: &p}, env(nil), refs, "linux", "/h", 1)
	if err != nil || c.WeekStart != time.Sunday || !c.Offline || c.UserRates["BRL"].PerUSD != "5.4" || c.Retention != 730*24*time.Hour ||
		c.PriceRefresh != 48*time.Hour || c.ExportProjectNames != "basename" || c.TimezoneName != "America/Sao_Paulo" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestEnvAndValueErrors(t *testing.T) {
	bad := []map[string]string{
		{"SEETOK_OFFLINE": "maybe"}, {"SEETOK_NO_DEFAULT_PATHS": "x"}, {"SEETOK_REFRESH_INTERVAL": "soon"},
		{"SEETOK_LOG_LEVEL": "loud"}, {"SEETOK_LOG_FORMAT": "xml"}, {"SEETOK_TIMEZONE": "Nowhere/X"},
		{"SEETOK_CONFIG": "/does/not/exist.yaml"},
	}
	for _, e := range bad {
		if _, err := load(Flags{}, env(e), refs, "linux", "/h", 1); err == nil {
			t.Errorf("accepted %v", e)
		}
	}
	for _, body := range []string{"currency:\n  fx_refresh_interval: never\n", "pricing:\n  refresh_interval: x\n", "catalog:\n  retention: -3d\n",
		"refresh_interval: later\n", "[not: yaml"} {
		p := writeCfg(t, body)
		if _, err := load(Flags{ConfigFile: &p}, env(nil), refs, "linux", "/h", 1); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
	if _, err := load(Flags{MaxRequests: new(0)}, env(nil), refs, "linux", "/h", 1); err == nil {
		t.Error("max requests 0")
	}
	c, err := load(Flags{ParseWorkers: new(0), Listen: new("127.0.0.1:9"), LogFile: new("/tmp/x"), Quiet: new(true), MetricsListen: new(":9"),
		TokenFile: new("~/tok"), AllowedHosts: &[]string{"a"}, ProjectNames: new("full"), Catalog: new("/c.db"), LogLevel: new("debug"),
		LogFormat: new("text"), Offline: new(true), Currency: new("eur")}, env(map[string]string{"SEETOK_LISTEN": "1.2.3.4:1", "SEETOK_TOKEN_FILE": "/e"}), refs, "linux", "/h", 1)
	if err != nil || c.ParseWorkers != 1 || c.Listen != "127.0.0.1:9" || !c.ListenExplicit || c.Catalog != "/c.db" || c.TokenFile != "/h/tok" || c.Currency != "EUR" {
		t.Fatalf("%+v %v", c, err)
	}
}

func FuzzParseFile(f *testing.F) {
	f.Add("data_dir: /x\nsources:\n  cursor:\n    enabled: false\n")
	f.Add("token: x")
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ParseFile([]byte(s), []string{"claude-code", "opencode", "cursor"})
	})
}
