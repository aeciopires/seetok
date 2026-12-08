// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/refresh"
	"github.com/aeciopires/seetok/internal/server"
	"github.com/aeciopires/seetok/internal/version"
)

// PortAttempts is how many following ports are tried when the default port
// is busy and no port was set explicitly (decision D2).
const PortAttempts = 20

func listen(addr string, explicit bool) (net.Listener, error) {
	var lc net.ListenConfig
	ctx := context.Background()
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err == nil || explicit {
		return ln, err
	}
	host, portStr, perr := net.SplitHostPort(addr)
	port, aerr := strconv.Atoi(portStr)
	if perr != nil || aerr != nil {
		return nil, err
	}
	for i := 1; i <= PortAttempts; i++ {
		if ln, e := lc.Listen(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port+i))); e == nil {
			return ln, nil
		}
	}
	return nil, fmt.Errorf("ports %d-%d are busy: %w", port, port+PortAttempts, err)
}

func dashboardURL(ln net.Listener) string {
	addr := ln.Addr().(*net.TCPAddr)
	host := addr.IP.String()
	if addr.IP.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(addr.Port)) + "/"
}

func signalContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
}

func runWatch(cmd *cobra.Command, f *flagSet, defaultRun bool) error {
	a, err := newApp(cmd, f)
	if err != nil {
		return err
	}
	defer a.close()
	if defaultRun {
		a.adoptReadyPipe()
		defer a.closeReady()
	}
	ctx, stop := signalContext(cmd.Context())
	defer stop()
	rtPath := filepath.Join(a.cfg.DataDir, "instance.json")
	// A second seetok finds the running instance and prints its URL.
	if rt, err := server.ReadRuntime(rtPath); err == nil && server.Alive(ctx, rt) {
		fmt.Fprintf(a.out, "seetok is already running.\nDashboard: %s#token=%s\n", rt.URL, rt.Token)
		return nil
	}
	if defaultRun && a.ready == nil && a.shouldDetach() {
		return a.detach(ctx)
	}
	if err := a.openCatalog(ctx, catalog.ReadWrite); err != nil {
		if errors.Is(err, catalog.ErrLocked) && defaultRun {
			return fmt.Errorf("%w (is `seetok collect` running?)", err)
		}
		return err
	}
	a.warnIfBeyondLoopback()
	ln, err := listen(a.cfg.Listen, a.cfg.ListenExplicit)
	if err != nil {
		return err
	}
	token, err := a.sessionToken()
	if err != nil {
		return err
	}
	loop := &refresh.Loop{Runner: a.runner, Interval: a.cfg.RefreshInterval, Maintenance: a.maintain, Log: a.log}
	srv := &server.Server{
		Catalog: a.cat, Config: a.cfg, Runner: a.runner, Prices: a.table.Load, PriceStatus: a.priceStatus,
		Rate: a.fx.Rate, Metrics: a.metrics, Log: a.log, Mode: "watch", Home: a.home,
		OnRefresh: loop.Trigger, NextRun: loop.NextRun, Token: token,
	}
	url := dashboardURL(ln)
	if err := serveAll(ctx, a, srv, ln, func() {
		_ = server.WriteRuntime(rtPath, server.Runtime{PID: os.Getpid(), URL: url, Token: token, Version: version.Get().Version, StartedAt: time.Now().UTC()})
		fmt.Fprintf(a.out, "Dashboard: %s#token=%s\n", url, token)
		a.closeReady()
		a.log.Info("dashboard ready", "component", "server", "url", url) // never the token
		loop.Run(ctx)
	}); err != nil {
		return err
	}
	server.RemoveRuntime(rtPath)
	return nil
}

// warnBeyondLoopback is logged when the server listens beyond loopback (plan
// 7.6 rule 11): the session token still guards every data route, but it is the
// only access control and plain HTTP carries it unencrypted.
const warnBeyondLoopback = "listening beyond loopback: the session token is the only access control and plain HTTP carries it " +
	"unencrypted over the network; the dashboard reveals project names and usage. Prefer an SSH tunnel, or put it behind a TLS proxy " +
	"that authenticates users"

// warnIfBeyondLoopback shows warnBeyondLoopback on the terminal (whatever the
// log level, like the URL) and logs it.
func (a *app) warnIfBeyondLoopback() {
	if !isLoopback(a.cfg.Listen) {
		fmt.Fprintln(a.out, "Warning: "+warnBeyondLoopback+".")
		a.log.Warn(warnBeyondLoopback, "component", "server", "listen", a.cfg.Listen)
	}
}

func runServe(cmd *cobra.Command, f *flagSet) error {
	a, err := newApp(cmd, f)
	if err != nil {
		return err
	}
	defer a.close()
	ctx, stop := signalContext(cmd.Context())
	defer stop()
	if err := a.openCatalog(ctx, catalog.ReadOnly); err != nil {
		return err
	}
	a.warnIfBeyondLoopback()
	ln, err := listen(a.cfg.Listen, a.cfg.ListenExplicit)
	if err != nil {
		return err
	}
	token, err := a.sessionToken()
	if err != nil {
		return err
	}
	srv := &server.Server{Catalog: a.cat, Config: a.cfg, Prices: a.table.Load, PriceStatus: a.priceStatus, Rate: a.fx.Rate,
		Metrics: a.metrics, Log: a.log, Mode: "serve", Home: a.home, Token: token}
	url := dashboardURL(ln)
	return serveAll(ctx, a, srv, ln, func() {
		fmt.Fprintf(a.out, "Dashboard: %s#token=%s\n", url, token)
		a.log.Info("dashboard ready (read-only)", "component", "server", "url", url)
		<-ctx.Done()
	})
}

// serveAll runs the HTTP server(s), calls ready once the listener accepts
// connections (the URL is printed only then), and shuts down gracefully.
func serveAll(ctx context.Context, a *app, srv *server.Server, ln net.Listener, ready func()) error {
	hs := &http.Server{
		Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 2 * time.Minute, IdleTimeout: 120 * time.Second,
	}
	errc := make(chan error, 2)
	go func() { errc <- hs.Serve(ln) }()
	var ms *http.Server
	if a.cfg.MetricsListen != "" {
		var lc net.ListenConfig
		mln, err := lc.Listen(ctx, "tcp", a.cfg.MetricsListen)
		if err != nil {
			return err
		}
		fmt.Fprintln(a.out, "Warning: --metrics-listen serves /metrics without the session token.")
		a.log.Warn("--metrics-listen serves /metrics without the session token", "component", "server", "listen", a.cfg.MetricsListen)
		ms = &http.Server{Handler: srv.MetricsHandler(), ReadHeaderTimeout: 10 * time.Second}
		go func() { errc <- ms.Serve(mln) }()
	}
	done := make(chan struct{})
	go func() { ready(); close(done) }()
	select {
	case <-done:
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = hs.Shutdown(shutCtx)
	if ms != nil {
		_ = ms.Shutdown(shutCtx)
	}
	<-done
	return nil
}

// sessionToken reads --token-file once (never logged) or generates a new
// token for this start.
func (a *app) sessionToken() (string, error) {
	if a.cfg.TokenFile == "" {
		return server.NewToken()
	}
	data, err := os.ReadFile(a.cfg.TokenFile)
	if err != nil {
		return "", fmt.Errorf("token file: %w", err)
	}
	tok := strings.TrimSpace(string(data))
	if len(tok) < 32 || strings.ContainsAny(tok, " \t\r\n#&") {
		return "", errors.New("token file: the token must have at least 32 characters and no spaces, '#' or '&'")
	}
	return tok, nil
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
