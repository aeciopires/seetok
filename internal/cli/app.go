// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pipeline"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/sqlitesrc"
	"github.com/aeciopires/seetok/internal/version"
)

// app holds everything a command needs.
type app struct {
	cfg     *config.Config
	log     *slog.Logger
	metrics *observability.Metrics
	net     *netclient.Client
	store   *pricing.Store
	fx      *currency.Service
	table   atomic.Pointer[pricing.Table]
	cat     *catalog.Catalog
	runner  *pipeline.Runner
	home    string
	out     io.Writer
	logFile *os.File
	ready   *os.File // background child: pipe to the parent, closed once the URL is sent
}

// defaultLogFile is config.DefaultLogFile (a variable for tests).
var defaultLogFile = config.DefaultLogFile

// transport overrides the outbound transport (tests only; nil in production).
var transport http.RoundTripper

// ErrUnsafeDataDir is returned when the data directory is not safe to use.
var ErrUnsafeDataDir = errors.New("unsafe data directory")

// EnsureDataDir creates the data directory (0700) and refuses a symlink, a
// directory owned by another user or one writable by others (plan 7.9, R15).
func EnsureDataDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symbolic link", ErrUnsafeDataDir, dir)
	}
	if !st.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrUnsafeDataDir, dir)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return fmt.Errorf("%w: %s belongs to another user", ErrUnsafeDataDir, dir)
	}
	if st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%w: %s is writable by other users (chmod 700 it)", ErrUnsafeDataDir, dir)
	}
	return nil
}

// newApp loads config and builds the shared services. It does not open the
// catalog.
func newApp(cmd *cobra.Command, f *flagSet) (*app, error) {
	cfg, err := config.Load(f.toConfig(cmd), os.Getenv, registry.Refs())
	if err != nil {
		return nil, err
	}
	a := &app{cfg: cfg, out: cmd.OutOrStdout()}
	a.home, _ = os.UserHomeDir()
	// Logs (flag > env > config > default): the log file the user set; else
	// stdout in a container, where `docker logs` reads them; else
	// config.DefaultLogFile, falling back to stderr when it cannot be used
	// (for example a file of another user in the shared /tmp).
	var logw io.Writer = os.Stderr
	switch {
	case cfg.LogFileSet:
		lf, err := openLogFile(cfg.LogFile)
		if err != nil {
			return nil, fmt.Errorf("log file: %w", err)
		}
		a.logFile, logw = lf, lf
	case inContainer():
		logw = os.Stdout
	default:
		cfg.LogFile = defaultLogFile
		if lf, err := openLogFile(cfg.LogFile); err == nil {
			a.logFile, logw = lf, lf
		} else {
			fmt.Fprintf(os.Stderr, "seetok: cannot use the log file %s (%v); logging to stderr (set --log-file, SEETOK_LOG_FILE or log_file)\n", cfg.LogFile, err)
		}
	}
	level := cfg.LogLevel
	if cfg.Quiet && level != "debug" {
		level = "error"
	}
	a.log = observability.NewLogger(logw, level, cfg.LogFormat)
	slog.SetDefault(a.log)
	a.metrics = observability.NewMetrics()
	observability.DeclareSeetok(a.metrics)
	vi := version.Get()
	a.metrics.Set("seetok_build_info", 1, vi.Version, vi.Commit, vi.GoVersion)
	a.net = netclient.New(netclient.Options{Offline: cfg.Offline, Logger: a.log, Transport: transport})
	a.store = &pricing.Store{
		CachePath: filepath.Join(cfg.DataDir, "prices.cache.yaml"),
		UserPath:  filepath.Join(config.DefaultConfigDir(runtime.GOOS, a.home, os.Getenv), "prices.yaml"),
		Interval:  cfg.PriceRefresh, Client: a.net, Log: a.log,
	}
	if cfg.ConfigFile != "" {
		a.store.UserPath = filepath.Join(filepath.Dir(cfg.ConfigFile), "prices.yaml")
	}
	rates := map[string]struct{ PerUSD, AsOf string }{}
	for k, v := range cfg.UserRates {
		rates[k] = struct{ PerUSD, AsOf string }{v.PerUSD, v.AsOf}
	}
	a.fx = &currency.Service{Display: cfg.Currency, UserRates: rates, CachePath: filepath.Join(cfg.DataDir, "fx.cache.json"),
		Interval: cfg.FXRefreshInterval, Client: a.net}
	sqlitesrc.SnapshotRoot = filepath.Join(cfg.DataDir, "snapshots")
	t, err := a.store.Load()
	if err != nil {
		return nil, err
	}
	a.table.Store(t)
	return a, nil
}

// openCatalog opens the catalog. Writers also prepare the data directory,
// mark crashed runs, clean stale snapshots and reprice when needed.
func (a *app) openCatalog(ctx context.Context, mode catalog.Mode) error {
	if mode == catalog.ReadWrite {
		if err := EnsureDataDir(a.cfg.DataDir); err != nil {
			return err
		}
		if dir := filepath.Dir(a.cfg.Catalog); dir != a.cfg.DataDir {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
		}
	}
	cat, err := catalog.Open(ctx, a.cfg.Catalog, mode)
	if err != nil {
		if mode == catalog.ReadOnly && errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no catalog at %s yet: run `seetok collect` (or `seetok`) first", a.cfg.Catalog)
		}
		if errors.Is(err, catalog.ErrNewerSchema) || errors.Is(err, catalog.ErrNotACatalog) {
			return fmt.Errorf("%w; run `seetok catalog rebuild` to recreate it from the AI tools' files", err)
		}
		return err
	}
	a.cat = cat
	if mode == catalog.ReadWrite {
		if n, err := cat.MarkCrashedRuns(ctx); err == nil && n > 0 {
			a.log.Warn("previous collection was interrupted", "component", "catalog", "runs", n)
		}
		sqlitesrc.CleanupStale(sqlitesrc.SnapshotRoot, time.Hour)
		if err := pipeline.EnsurePriced(ctx, cat, a.table.Load(), a.log); err != nil {
			return err
		}
	}
	a.runner = &pipeline.Runner{Catalog: cat, Config: a.cfg, Prices: a.table.Load, Log: a.log, Metrics: a.metrics,
		Home: a.home, Env: os.Getenv, GOOS: runtime.GOOS}
	a.registerScrape()
	return nil
}

func (a *app) close() {
	if a.cat != nil {
		_ = a.cat.Close()
	}
	if a.logFile != nil {
		_ = a.logFile.Close()
	}
}

// maintain downloads the published price table and the exchange rate when
// due, then reprices.
func (a *app) maintain(ctx context.Context) {
	if a.cfg.Offline {
		return
	}
	if a.store.Due() {
		res, err := a.store.Download(ctx)
		if err != nil {
			a.log.Warn("price table could not be updated", "component", "pricing", "error", err.Error())
		} else if res.Updated {
			a.log.Info("price table updated", "component", "pricing", "version", res.Version)
		}
		if t, err := a.store.Load(); err == nil {
			a.table.Store(t)
			if res.Updated && a.cat != nil && a.cat.Writable() {
				if err := pipeline.EnsurePriced(ctx, a.cat, t, a.log); err != nil {
					a.log.Warn("reprice failed", "component", "pricing", "error", err.Error())
				}
			}
		}
	}
	if a.fx.Due() {
		if err := a.fx.Refresh(ctx); err != nil {
			a.log.Warn("exchange rate refresh failed", "component", "currency", "error", err.Error())
		}
	}
}

// registerScrape adds the scrape-time gauges computed from the catalog
// (cached 30 s).
func (a *app) registerScrape() {
	var last time.Time
	a.metrics.OnScrape(func(m *observability.Metrics) {
		if time.Since(last) < 30*time.Second {
			return
		}
		last = time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rows, err := a.cat.Rollups(ctx, catalog.Filter{}, false)
		if err != nil {
			return
		}
		type key struct{ tool, prov, model string }
		tok := map[key][5]int64{}
		cost := map[key]int64{}
		for _, r := range rows {
			k := key{r.Tool, r.Provider, r.Model}
			v := tok[k]
			v[0] += r.Tokens.Input
			v[1] += r.Tokens.Output
			v[2] += r.Tokens.CacheRead
			v[3] += r.Tokens.CacheWrite5m + r.Tokens.CacheWrite1h
			v[4] += r.Tokens.Reasoning
			tok[k] = v
			cost[k] += r.CostPico
		}
		m.ResetFamily("seetok_usage_tokens_total")
		m.ResetFamily("seetok_usage_cost_usd_total")
		for k, v := range tok {
			for i, t := range []string{"input", "output", "cache_read", "cache_write", "reasoning"} {
				m.Set("seetok_usage_tokens_total", float64(v[i]), k.tool, k.prov, k.model, t)
			}
			m.Set("seetok_usage_cost_usd_total", float64(cost[k])/1e12, k.tool, k.prov, k.model)
		}
		if ms, err := a.cat.Models(ctx); err == nil {
			n := 0
			for _, x := range ms {
				if x.Unknown > 0 {
					n++
				}
			}
			m.Set("seetok_price_unknown_models", float64(n))
		}
	})
}
