// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/aeciopires/seetok/internal/aggregate"
	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/doctor"
	"github.com/aeciopires/seetok/internal/generator"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/pipeline"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/version"
)

func printJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func (a *app) priceStatus() pricing.Status { return a.store.Status() }

func (a *app) money(pico int64) string {
	st := a.fx.Rate()
	if st.Rate != nil && st.Rate.Code != "USD" {
		if v, err := currency.Convert(pico, *st.Rate); err == nil {
			return v + " " + st.Rate.Code
		}
	}
	v, _ := currency.Convert(pico, model.CurrencyRate{Code: "USD", PerUSD: "1"})
	return v + " USD"
}

// ---- collect

func collectCmd(f *flagSet, addSource func(*cobra.Command)) *cobra.Command {
	var summary, asJSON bool
	var period string
	c := &cobra.Command{
		Use: "collect", Short: "Run every enabled collector once into the catalog", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			ctx, stop := signalContext(cmd.Context())
			defer stop()
			if err := a.openCatalog(ctx, catalog.ReadWrite); err != nil {
				return err
			}
			a.maintain(ctx)
			if err := pipeline.EnsurePriced(ctx, a.cat, a.table.Load(), a.log); err != nil {
				return err
			}
			res, err := a.runner.Run(ctx, "cli")
			if res == nil {
				return err
			}
			if !summary {
				if asJSON {
					return errors.Join(err, printJSON(a.out, res))
				}
				fmt.Fprintf(a.out, "Collection %s: %d new events, %d skipped records in %s.\n", res.Status, res.EventsNew, res.Skipped, res.Duration.Round(time.Millisecond))
				return err
			}
			return errors.Join(err, printSummary(ctx, a, period, asJSON))
		},
	}
	addSource(c)
	c.Flags().BoolVar(&summary, "summary", false, "print the totals per period")
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	c.Flags().StringVar(&period, "period", "day", "summary period: day, week or month")
	return c
}

func printSummary(ctx context.Context, a *app, period string, asJSON bool) error {
	g, err := aggregate.ParseGranularity(period)
	if err != nil || g == aggregate.Hour {
		return fmt.Errorf("--period must be day, week or month")
	}
	rows, err := a.cat.Rollups(ctx, catalog.Filter{}, true)
	if err != nil {
		return err
	}
	if aggregate.NeedsEventLevel(a.cfg.Timezone, time.Time{}, time.Time{}) {
		if rows, err = a.cat.Events(ctx, catalog.Filter{}); err != nil {
			return err
		}
	}
	pts := aggregate.Series(rows, g, a.cfg.Timezone, a.cfg.WeekStart, "tool")
	sum := aggregate.Summarize(rows)
	if asJSON {
		return printJSON(a.out, map[string]any{"period": g, "timezone": a.cfg.TimezoneName, "currency": a.fx.Rate(),
			"price_table": a.table.Load().Version, "totals": sum, "points": pts})
	}
	tw := tabwriter.NewWriter(a.out, 2, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "Period\tTool\tCalls\tInput\tOutput\tCache read\tCache write\tTotal\tCost\t")
	for _, p := range pts {
		cost := a.money(p.CostPico)
		if p.Partial > 0 {
			cost = ">= " + cost
		}
		if p.Unknown > 0 {
			cost += fmt.Sprintf(" (+%d unpriced)", p.Unknown)
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t\n", periodLabel(p.Start, g), p.Group, p.Events, p.Tokens.Input,
			p.Tokens.Output, p.Tokens.CacheRead, p.Tokens.CacheWrite5m+p.Tokens.CacheWrite1h, p.Total, cost)
	}
	fmt.Fprintf(tw, "Total\t\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t\n", sum.Events, sum.Tokens.Input, sum.Tokens.Output, sum.Tokens.CacheRead,
		sum.Tokens.CacheWrite5m+sum.Tokens.CacheWrite1h, sum.Total, a.money(sum.CostPico))
	if err := tw.Flush(); err != nil {
		return err
	}
	if sum.Unknown > 0 {
		fmt.Fprintf(a.out, "\n%d model calls have no known price (see `seetok prices show --unknown`).\n", sum.Unknown)
	}
	fmt.Fprintf(a.out, "Costs are estimates (price table %s). Timezone: %s.\n", a.table.Load().Version, a.cfg.TimezoneName)
	return nil
}

func periodLabel(t time.Time, g aggregate.Granularity) string {
	switch g {
	case aggregate.Month:
		return t.Format("2006-01")
	case aggregate.Week:
		return "week of " + t.Format(time.DateOnly)
	}
	return t.Format(time.DateOnly)
}

// ---- export

func exportCmd(f *flagSet, addSource func(*cobra.Command)) *cobra.Command {
	var format, out, from, to, title, names string
	var collect, anonymize, private bool
	c := &cobra.Command{
		Use: "export", Short: "Write the static offline dashboard (HTML) or the aggregated data (JSON)", Args: cobra.NoArgs,
		Long: `Write the static offline dashboard (HTML) or the aggregated data (JSON).

An export holds no prompt, answer or code, but it is still personal data: it
shows which models you used, when you worked, how much it cost and, depending
on --project-names, your project names. --anonymize also replaces session,
project and source ids by ordinals. The file is written 0644 because exports
are meant to be shared; use --private for 0600 (an existing file keeps its mode
unless --private is given).`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			ctx, stop := signalContext(cmd.Context())
			defer stop()
			if format != "html" && format != "json" {
				return fmt.Errorf("--format must be html or json")
			}
			mode := catalog.ReadOnly
			if collect {
				mode = catalog.ReadWrite
			}
			if err := a.openCatalog(ctx, mode); err != nil {
				return err
			}
			if collect {
				if _, err := a.runner.Run(ctx, "cli"); err != nil {
					return err
				}
			}
			o := generator.Options{
				Tools: a.cfg.Tools, ProjectNames: a.cfg.ExportProjectNames, Aliases: a.cfg.Aliases, Title: title,
				Timezone: a.cfg.Timezone, TimezoneName: a.cfg.TimezoneName, WeekStart: a.cfg.WeekStart, Currency: a.cfg.Currency,
				Rate: a.fx.Rate(), Prices: a.table.Load(), PriceStatus: a.priceStatus(), Mode: "export", Offline: a.cfg.Offline,
				Anonymize: anonymize,
			}
			if cmd.Flags().Changed("project-names") {
				o.ProjectNames = names
			}
			if o.From, err = parseDay(from, a.cfg.Timezone, false); err != nil {
				return err
			}
			if o.To, err = parseDay(to, a.cfg.Timezone, true); err != nil {
				return err
			}
			if !cmd.Flags().Changed("tools") {
				o.Tools = nil // all tools in the catalog, including bricks not in this build
			}
			p, err := generator.Build(ctx, a.cat, o)
			if err != nil {
				return err
			}
			if out == "" {
				out = "seetok." + format
			}
			perm := os.FileMode(0o644) // exports are meant to be shared (plan 7.6 rule 9)
			if private {
				perm = 0o600
			}
			fh, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
			if err != nil {
				return err
			}
			if private { // also tighten a file that already existed
				if err := fh.Chmod(perm); err != nil {
					return errors.Join(err, fh.Close())
				}
			}
			bw := bufio.NewWriter(fh)
			if format == "html" {
				err = generator.WriteHTML(bw, p)
			} else {
				err = generator.WriteJSON(bw, p)
			}
			err = errors.Join(err, bw.Flush(), fh.Close())
			if err != nil {
				return err
			}
			note := ""
			if private {
				note = ", mode 0600"
			}
			fmt.Fprintf(a.out, "Wrote %s (project names: %s%s).\n", out, p.Meta.ProjectNames, note)
			return nil
		},
	}
	addSource(c)
	fl := c.Flags()
	fl.StringVar(&format, "format", "html", "html (offline dashboard) or json")
	fl.StringVar(&out, "out", "", "output file (default seetok.html / seetok.json)")
	fl.StringVar(&from, "from", "", "first day (YYYY-MM-DD, in --timezone); default all data")
	fl.StringVar(&to, "to", "", "last day (YYYY-MM-DD, inclusive); default all data")
	fl.StringVar(&title, "title", "seetok", "dashboard title")
	fl.StringVar(&names, "project-names", "hash", "project names: hash (default), basename or full")
	fl.BoolVar(&collect, "collect", false, "collect before exporting")
	fl.BoolVar(&anonymize, "anonymize", false, "replace session, project and source ids and project names by ordinals")
	fl.BoolVar(&private, "private", false, "write the file with mode 0600 instead of 0644")
	return c
}

func parseDay(v string, loc *time.Location, end bool) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation(time.DateOnly, v, loc)
	if err != nil {
		return t, fmt.Errorf("invalid date %q (use YYYY-MM-DD)", v)
	}
	if end {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

// ---- prices

func pricesCmd(f *flagSet) *cobra.Command {
	c := &cobra.Command{Use: "prices", Short: "Show or refresh the price table"}
	var unknown, asJSON bool
	show := &cobra.Command{
		Use: "show", Short: "Show the effective price table with sources and refresh status", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			t := a.table.Load()
			if unknown {
				if err := a.openCatalog(cmd.Context(), catalog.ReadOnly); err != nil {
					return err
				}
				ms, err := a.cat.Models(cmd.Context())
				if err != nil {
					return err
				}
				ms = slices.DeleteFunc(ms, func(m catalog.ModelRow) bool { return m.Unknown == 0 })
				if asJSON {
					return printJSON(a.out, map[string]any{"price_table": t.Version, "unknown": ms})
				}
				if len(ms) == 0 {
					fmt.Fprintln(a.out, "Every model seen has a price.")
					return nil
				}
				tw := tabwriter.NewWriter(a.out, 2, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "PROVIDER\tMODEL\tTOOL\tCALLS WITHOUT PRICE")
				for _, m := range ms {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%d\n", m.Provider, m.Model, m.Tool, m.Unknown)
				}
				_ = tw.Flush()
				fmt.Fprintf(a.out, "\nAdd these models to %s to price them.\n", a.store.UserPath)
				return nil
			}
			var entries []*generator.EntryOut
			for _, e := range t.AllEntries() {
				entries = append(entries, generator.EntryFor(&e))
			}
			st := a.priceStatus()
			if asJSON {
				return printJSON(a.out, map[string]any{"version": t.Version, "layers": t.Layers, "published": st, "entries": entries})
			}
			fmt.Fprintf(a.out, "Price table %s (USD per million tokens)\n", t.Version)
			fmt.Fprintf(a.out, "  published table %s (%s), last download %s, last attempt %s%s\n", st.Version, st.Source,
				fmtWhen(st.DownloadedAt), fmtWhen(st.LastAttempt), prefix(" — last error: ", st.LastError))
			for _, l := range t.Layers {
				fmt.Fprintf(a.out, "  layer %-8s %4d entries  %s\n", l.Name, l.Entries, l.Source)
			}
			tw := tabwriter.NewWriter(a.out, 2, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "\nPROVIDER\tMODEL\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE 5M\tCACHE WRITE 1H\tTIERS\tLAYER\tRETRIEVED")
			for _, e := range entries {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\n", e.Provider, e.Model, trim(e.Input), trim(e.Output),
					trim(e.CacheRead), trim(e.CacheWrite5m), trim(e.CacheWrite1h), e.Tiers, e.Layer, fmtWhen(e.RetrievedAt))
			}
			return tw.Flush()
		},
	}
	show.Flags().BoolVar(&unknown, "unknown", false, "list models seen without a price")
	show.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	var fx bool
	update := &cobra.Command{
		Use: "update", Short: "Download the published price table now (normally every 30 days)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			if a.cfg.Offline {
				return errors.New("prices update needs the network; it is refused with --offline")
			}
			res, err := a.store.Download(cmd.Context())
			if err != nil {
				return fmt.Errorf("price table could not be updated (still using %s): %w", a.priceStatus().Version, err)
			}
			switch {
			case res.NotModified:
				fmt.Fprintf(a.out, "Price table %s is up to date.\n", res.Version)
			case res.Updated:
				fmt.Fprintf(a.out, "Price table updated to %s.\n", res.Version)
			default:
				fmt.Fprintf(a.out, "Price table %s downloaded.\n", res.Version)
			}
			if fx {
				if err := a.fx.Refresh(cmd.Context()); err != nil {
					fmt.Fprintf(a.out, "exchange rate: failed (%s)\n", err)
				} else if st := a.fx.Rate(); st.Rate != nil {
					fmt.Fprintf(a.out, "exchange rate: 1 USD = %s %s\n", st.Rate.PerUSD, st.Rate.Code)
				}
			}
			t, err := a.store.Load()
			if err != nil {
				return err
			}
			a.table.Store(t)
			if err := a.openCatalog(cmd.Context(), catalog.ReadWrite); err != nil {
				if errors.Is(err, catalog.ErrLocked) {
					fmt.Fprintln(a.out, "The running seetok reprices the catalog at its next refresh.")
					return nil
				}
				return err
			}
			fmt.Fprintf(a.out, "Catalog priced with table %s.\n", t.Version)
			return nil
		},
	}
	update.Flags().BoolVar(&fx, "fx", false, "also refresh the PTAX exchange rate")
	c.AddCommand(show, update)
	return c
}

func trim(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return cmp.Or(s, "-")
}

func prefix(p, s string) string {
	if s == "" {
		return ""
	}
	return p + s
}

func fmtWhen(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Format(time.DateOnly)
}

// ---- catalog

func catalogCmd(f *flagSet, addSource func(*cobra.Command)) *cobra.Command {
	c := &cobra.Command{Use: "catalog", Short: "Back up, restore, verify, rebuild, reprice or delete the catalog"}
	var out, from string
	var yes bool
	backup := &cobra.Command{
		Use: "backup", Short: "Consistent online copy (VACUUM INTO), written 0600", Args: cobra.NoArgs,
		Long: `Write a consistent online copy of the catalog (VACUUM INTO) with mode 0600.

A backup is the whole catalog: no prompt, answer or code, but absolute project
paths, the tools' session and message ids, models, timestamps and costs. Keep it
as private as the data directory.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			if out == "" {
				return errors.New("--out is required")
			}
			if err := a.openCatalog(cmd.Context(), catalog.ReadOnly); err != nil {
				return err
			}
			if err := a.cat.Backup(cmd.Context(), out); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Backup written to %s.\n", out)
			return nil
		},
	}
	backup.Flags().StringVar(&out, "out", "", "backup file")
	restore := &cobra.Command{
		Use: "restore", Short: "Validated, atomic restore (refused while another seetok has the catalog open)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			if from == "" {
				return errors.New("--from is required")
			}
			if err := EnsureDataDir(a.cfg.DataDir); err != nil {
				return err
			}
			if err := catalog.Restore(cmd.Context(), a.cfg.Catalog, from); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Catalog restored from %s.\n", from)
			return nil
		},
	}
	restore.Flags().StringVar(&from, "from", "", "backup file")
	var verifyJSON bool
	verify := &cobra.Command{
		Use: "verify", Short: "Integrity, foreign keys, schema version and rollup consistency", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			if err := a.openCatalog(cmd.Context(), catalog.ReadOnly); err != nil {
				return err
			}
			rep, err := a.cat.Verify(cmd.Context())
			if err != nil {
				return err
			}
			if verifyJSON {
				_ = printJSON(a.out, rep)
			} else {
				fmt.Fprintf(a.out, "integrity: %s\nforeign key issues: %d\nschema version: %d (binary %d)\nrollup mismatches: %d\nevents: %d\n",
					rep.Integrity, rep.ForeignKeyIssue, rep.SchemaVersion, catalog.SchemaVersion, rep.RollupMismatch, rep.Events)
			}
			if !rep.OK() {
				return errors.New("catalog verify failed")
			}
			return nil
		},
	}
	verify.Flags().BoolVar(&verifyJSON, "json", false, "print JSON")
	rebuild := &cobra.Command{
		Use: "rebuild", Short: "Delete the catalog and collect again from the AI tools' files", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			ctx, stop := signalContext(cmd.Context())
			defer stop()
			var oldFirst time.Time
			var oldEvents int64
			if cat, err := catalog.Open(ctx, a.cfg.Catalog, catalog.ReadOnly); err == nil {
				oldFirst, _, _ = cat.Range(ctx)
				if v, err := cat.Verify(ctx); err == nil {
					oldEvents = v.Events
				}
				cat.Close()
			}
			if !yes {
				fmt.Fprintf(a.out, "This deletes %s (%d events) and collects again from the files the AI tools still keep.\nType yes to continue: ", a.cfg.Catalog, oldEvents)
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if strings.TrimSpace(line) != "yes" {
					return errors.New("aborted")
				}
			}
			if err := catalog.Remove(a.cfg.Catalog); err != nil {
				return err
			}
			if err := a.openCatalog(ctx, catalog.ReadWrite); err != nil {
				return err
			}
			res, err := a.runner.Run(ctx, "cli")
			if err != nil {
				return err
			}
			newFirst, _, _ := a.cat.Range(ctx)
			fmt.Fprintf(a.out, "Rebuilt: %d events collected.\n", res.EventsNew)
			if !oldFirst.IsZero() && (newFirst.IsZero() || newFirst.After(oldFirst)) {
				fmt.Fprintf(a.out, "Note: the old catalog had events from %s; the AI tools no longer keep data that old.\n", oldFirst.Format(time.DateOnly))
			}
			return nil
		},
	}
	rebuild.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	addSource(rebuild)
	var deleteYes bool
	del := &cobra.Command{
		Use: "delete", Short: "Delete all of seetok's history (the catalog and leftover snapshots), after confirmation", Args: cobra.NoArgs,
		Long: `Delete all of seetok's history: the catalog (with its -wal and -shm files) and
any leftover snapshot copies, after typing yes (or with --yes).

The AI tools' own files, your backups, your exports and the price and exchange
rate caches are not touched. Refused while another seetok has the catalog open.
The next seetok run collects again whatever the tools still keep on disk.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			snapshots := filepath.Join(a.cfg.DataDir, "snapshots")
			_, errCat := os.Stat(a.cfg.Catalog)
			_, errSnap := os.Stat(snapshots)
			if errors.Is(errCat, os.ErrNotExist) && errors.Is(errSnap, os.ErrNotExist) {
				fmt.Fprintf(a.out, "Nothing to delete: there is no catalog at %s.\n", a.cfg.Catalog)
				return nil
			}
			var events int64
			var first, last time.Time
			if cat, err := catalog.Open(cmd.Context(), a.cfg.Catalog, catalog.ReadOnly); err == nil {
				first, last, _ = cat.Range(cmd.Context())
				if v, err := cat.Verify(cmd.Context()); err == nil {
					events = v.Events
				}
				cat.Close()
			}
			if !deleteYes {
				span := ""
				if !first.IsZero() {
					span = fmt.Sprintf(" from %s to %s", first.Format(time.DateOnly), last.Format(time.DateOnly))
				}
				fmt.Fprintf(a.out, "This permanently deletes seetok's history: %s (%d events%s) and leftover snapshots in %s.\n"+
					"The AI tools' files, your backups and your exports are not touched. The next seetok run collects again\n"+
					"whatever the tools still keep; to avoid that, disable the sources (sources.<tool>.enabled: false).\n"+
					"Type yes to continue: ", a.cfg.Catalog, events, span, snapshots)
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if strings.TrimSpace(line) != "yes" {
					return errors.New("aborted")
				}
			}
			if err := catalog.Remove(a.cfg.Catalog, snapshots); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "History deleted (%d events).\n", events)
			return nil
		},
	}
	del.Flags().BoolVar(&deleteYes, "yes", false, "do not ask for confirmation")
	reprice := &cobra.Command{
		Use: "reprice", Short: "Recompute the cost of stored events with the current price table", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			if err := a.openCatalog(cmd.Context(), catalog.ReadWrite); err != nil {
				return err
			}
			t := a.table.Load()
			n, err := a.cat.Reprice(cmd.Context(), t.Price)
			if err != nil {
				return err
			}
			if err := a.cat.RecordPriceTable(cmd.Context(), t.Version, nil); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "%d events repriced with table %s.\n", n, t.Version)
			return nil
		},
	}
	c.AddCommand(backup, restore, verify, rebuild, reprice, del)
	return c
}

// ---- doctor, healthcheck, version

func doctorCmd(f *flagSet) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use: "doctor", Short: "Diagnose the environment, collectors, catalog, prices and currency", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd, f)
			if err != nil {
				return err
			}
			defer a.close()
			rep := doctor.Run(cmd.Context(), doctor.Inputs{Config: a.cfg, Store: a.store, FX: a.fx, Home: a.home, Env: os.Getenv})
			if asJSON {
				return printJSON(a.out, rep)
			}
			doctor.WriteText(a.out, rep)
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func healthcheckCmd(f *flagSet) *cobra.Command {
	var url string
	var timeout time.Duration
	c := &cobra.Command{
		Use: "healthcheck", Short: "GET /healthz of the configured listener (exit 0 healthy, 1 unhealthy)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if url == "" {
				listen := cmp.Or(os.Getenv("SEETOK_LISTEN"), config.DefaultListen)
				host, port, err := net.SplitHostPort(listen)
				if err != nil {
					return err
				}
				if host == "" || host == "0.0.0.0" || host == "::" {
					host = "127.0.0.1"
				}
				url = "http://" + net.JoinHostPort(host, port) + "/healthz"
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
			if err != nil {
				return fmt.Errorf("unhealthy: %w", err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("unhealthy: HTTP %d", resp.StatusCode)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "healthy")
			return nil
		},
	}
	c.Flags().StringVar(&url, "url", "", "health URL (default derived from SEETOK_LISTEN / --listen default)")
	c.Flags().DurationVar(&timeout, "timeout", 2*time.Second, "request timeout")
	_ = f
	return c
}

func versionCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use: "version", Short: "Print version, commit, build date, Go version, platform, license and source URL", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v := version.Get()
			if asJSON {
				return printJSON(cmd.OutOrStdout(), v)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "seetok %s\ncommit: %s\nbuilt: %s\ngo: %s\nplatform: %s/%s\nlicense: %s\nsource: %s\n",
				v.Version, v.Commit, v.BuildDate, v.GoVersion, v.OS, v.Arch, v.License, v.SourceURL)
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}
