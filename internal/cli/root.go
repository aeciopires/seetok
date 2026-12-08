// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package cli wires the cobra commands (plan 5.1).
package cli

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/version"

	_ "github.com/aeciopires/seetok/internal/collectors/all" // collector bricks
)

// flagSet holds every flag value; only flags that were set are applied.
type flagSet struct {
	configFile, dataDir, catalog, logLevel, logFormat, logFile, timezone, currency string
	quiet, offline, noDefaultPaths, foreground                                     bool
	tools                                                                          []string
	listen, metricsListen, projectNames, tokenFile                                 string
	refresh                                                                        time.Duration
	maxRequests, parseWorkers                                                      int
	allowedHosts                                                                   []string
}

func (f *flagSet) toConfig(cmd *cobra.Command) config.Flags {
	fl := cmd.Flags()
	ch := fl.Changed
	var out config.Flags
	strp := func(name string, v *string) *string {
		if ch(name) {
			return v
		}
		return nil
	}
	out.ConfigFile = strp("config", &f.configFile)
	out.DataDir = strp("data-dir", &f.dataDir)
	out.Catalog = strp("catalog", &f.catalog)
	out.LogLevel = strp("log-level", &f.logLevel)
	out.LogFormat = strp("log-format", &f.logFormat)
	out.LogFile = strp("log-file", &f.logFile)
	out.Timezone = strp("timezone", &f.timezone)
	out.Currency = strp("currency", &f.currency)
	if ch("quiet") {
		out.Quiet = &f.quiet
	}
	if fl.Lookup("foreground") != nil && ch("foreground") {
		out.Foreground = &f.foreground
	}
	if ch("offline") {
		out.Offline = &f.offline
	}
	if ch("tools") {
		out.Tools = &f.tools
	}
	if ch("no-default-paths") {
		out.NoDefaultPaths = &f.noDefaultPaths
	}
	out.ToolPaths = map[string][]string{}
	for _, b := range registry.All() {
		d := b.Descriptor()
		name := d.Short + "-path"
		if fl.Lookup(name) != nil && ch(name) {
			if v, err := fl.GetStringArray(name); err == nil {
				out.ToolPaths[d.ID] = v
			}
		}
	}
	if fl.Lookup("listen") != nil {
		out.Listen = strp("listen", &f.listen)
		out.MetricsListen = strp("metrics-listen", &f.metricsListen)
		out.TokenFile = strp("token-file", &f.tokenFile)
		if ch("max-concurrent-requests") {
			out.MaxRequests = &f.maxRequests
		}
		if ch("allowed-hosts") {
			out.AllowedHosts = &f.allowedHosts
		}
	}
	if fl.Lookup("refresh-interval") != nil && ch("refresh-interval") {
		out.RefreshInterval = &f.refresh
	}
	if fl.Lookup("project-names") != nil {
		out.ProjectNames = strp("project-names", &f.projectNames)
	}
	if fl.Lookup("parse-workers") != nil && ch("parse-workers") {
		out.ParseWorkers = &f.parseWorkers
	}
	return out
}

// NewRoot builds the command tree.
func NewRoot() *cobra.Command {
	f := &flagSet{}
	root := &cobra.Command{
		Use:   "seetok",
		Short: "See the tokens your AI coding tools use, 100% local",
		Long: `seetok reads (read-only) the usage data that AI coding tools already keep on
this computer, stores it in a local catalog and shows a dashboard of token
consumption and estimated cost. Without a subcommand it starts in the
background: it collects, serves the dashboard on loopback, prints the URL,
gives the terminal back and collects again every 5 minutes; ` + "`seetok stop`" + `
stops it (--foreground keeps it attached). Logs go to /tmp/seetok.log
(--log-file, SEETOK_LOG_FILE or log_file change it); in a container seetok
stays in the foreground and logs to stdout.`,
		Version:       version.Get().Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runWatch(cmd, f, true)
		},
	}
	root.SetVersionTemplate("seetok {{.Version}}\n")
	root.Flags().BoolP("version", "v", false, "print the version and exit")
	pf := root.PersistentFlags()
	pf.StringVar(&f.configFile, "config", "", "config file (default <config dir>/seetok/seetok.yaml; env SEETOK_CONFIG)")
	pf.StringVar(&f.dataDir, "data-dir", "", "data directory (default ~/seetok; env SEETOK_DATA_DIR)")
	pf.StringVar(&f.catalog, "catalog", "", "catalog file (default <data dir>/catalog.db; env SEETOK_CATALOG)")
	pf.StringVar(&f.logLevel, "log-level", config.DefaultLogLevel, "log level: debug, info, warn, error (env SEETOK_LOG_LEVEL)")
	pf.StringVar(&f.logFormat, "log-format", "json", "log format: json or text")
	pf.StringVar(&f.logFile, "log-file", "", "log file (default /tmp/seetok.log; stdout in a container; env SEETOK_LOG_FILE)")
	pf.BoolVar(&f.quiet, "quiet", false, "only log errors")
	pf.StringVar(&f.timezone, "timezone", "", "IANA timezone for periods (default: the system zone)")
	pf.StringVar(&f.currency, "currency", "USD", "display currency (ISO 4217); BRL uses the BCB PTAX rate")
	pf.BoolVar(&f.offline, "offline", false, "make no outbound request at all (env SEETOK_OFFLINE)")

	addSourceFlags := func(c *cobra.Command) {
		fl := c.Flags()
		fl.StringSliceVar(&f.tools, "tools", registry.IDs(), "tools to collect (comma-separated)")
		fl.BoolVar(&f.noDefaultPaths, "no-default-paths", false, "use only custom paths")
		for _, b := range registry.All() {
			d := b.Descriptor()
			fl.StringArray(d.Short+"-path", nil, "extra "+d.DisplayName+" data path (repeatable; env "+config.EnvPathsVar(d.Short)+")")
		}
		fl.IntVar(&f.parseWorkers, "parse-workers", 0, "files parsed in parallel (default min(8, CPUs))")
	}
	addServerFlags := func(c *cobra.Command, refresh bool) {
		fl := c.Flags()
		fl.StringVar(&f.listen, "listen", config.DefaultListen, "listen address (env SEETOK_LISTEN)")
		fl.StringVar(&f.metricsListen, "metrics-listen", "", "serve /metrics on a separate address")
		fl.IntVar(&f.maxRequests, "max-concurrent-requests", config.DefaultMaxRequests, "concurrent HTTP requests before 503")
		fl.StringVar(&f.projectNames, "project-names", "basename", "project names: hash, basename or full")
		fl.StringVar(&f.tokenFile, "token-file", "", "read a fixed session token from this file instead of generating one (env SEETOK_TOKEN_FILE)")
		fl.StringSliceVar(&f.allowedHosts, "allowed-hosts", nil, "extra Host names accepted when listening beyond loopback")
		if refresh {
			fl.DurationVar(&f.refresh, "refresh-interval", config.DefaultRefreshInterval, "collection interval (min 10s, 0 = manual only)")
		}
	}
	addSourceFlags(root)
	addServerFlags(root, true)
	root.Flags().BoolVar(&f.foreground, "foreground", false, "stay attached to the terminal instead of starting in the background (env SEETOK_FOREGROUND)")

	watch := &cobra.Command{
		Use: "watch", Short: "Collect, serve the dashboard and refresh every interval, in the foreground", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runWatch(cmd, f, false) },
	}
	addSourceFlags(watch)
	addServerFlags(watch, true)
	serve := &cobra.Command{
		Use: "serve", Short: "Serve an existing catalog read-only (no collection)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runServe(cmd, f) },
	}
	addServerFlags(serve, false)
	stop := &cobra.Command{
		Use: "stop", Short: "Stop the seetok running in the background", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runStop(cmd, f) },
	}
	root.AddCommand(watch, serve, stop, updateCmd(f), collectCmd(f, addSourceFlags), exportCmd(f, addSourceFlags), pricesCmd(f),
		catalogCmd(f, addSourceFlags), doctorCmd(f), healthcheckCmd(f), versionCmd())
	return root
}
