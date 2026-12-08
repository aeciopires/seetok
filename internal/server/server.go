// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package server is seetok's read-only HTTP server (plan 7.11): the dashboard,
// the JSON API, health endpoints and Prometheus metrics, with DNS-rebinding and
// CSRF protection and a strict CSP.
package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/aggregate"
	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/generator"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pipeline"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/privacy"
	"github.com/aeciopires/seetok/internal/version"
	"github.com/aeciopires/seetok/web"
)

// CSP of the served UI (no 'unsafe-inline').
const CSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; " +
	"font-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// RefreshCooldown is the minimum time between two manual refreshes.
var RefreshCooldown = 10 * time.Second

// Server serves one catalog.
type Server struct {
	Catalog     *catalog.Catalog
	Config      *config.Config
	Runner      *pipeline.Runner // nil in serve mode (read-only)
	Prices      func() *pricing.Table
	PriceStatus func() pricing.Status
	Rate        func() currency.Status
	Metrics     *observability.Metrics
	Log         *slog.Logger
	Mode        string // serve | watch
	Port        string // actual listening port
	Home        string
	OnRefresh   func(ctx context.Context, trigger string) (int64, error) // starts a manual run (watch)
	NextRun     func() time.Time
	// Token is the per-start session token (plan 7.11). Every data route
	// requires it as X-Seetok-Token (/metrics also as Authorization: Bearer).
	Token string

	sem chan struct{}
}

func (s *Server) loopbackListen() bool {
	host, _, err := net.SplitHostPort(s.Config.Listen)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// Handler builds the full handler chain.
func (s *Server) Handler() http.Handler {
	s.sem = make(chan struct{}, max(1, s.Config.MaxRequests))
	mux := http.NewServeMux()
	route := func(pattern, name string, h http.HandlerFunc) {
		mux.Handle(pattern, s.instrument(name, h))
	}
	route("GET /{$}", "/", s.index)
	route("GET /app/{asset}", "/app", s.asset)
	route("GET /healthz", "/healthz", func(w http.ResponseWriter, _ *http.Request) { s.writeJSON(w, 200, map[string]string{"status": "ok"}) })
	route("GET /readyz", "/readyz", s.readyz)
	if s.Config.MetricsListen == "" {
		route("GET /metrics", "/metrics", s.metrics)
	}
	route("GET /api/v1/version", "/api/v1/version", func(w http.ResponseWriter, _ *http.Request) { s.writeJSON(w, 200, version.Get()) })
	route("GET /api/v1/tools", "/api/v1/tools", s.tools)
	route("GET /api/v1/status", "/api/v1/status", s.status)
	route("GET /api/v1/summary", "/api/v1/summary", s.summary)
	route("GET /api/v1/timeseries", "/api/v1/timeseries", s.timeseries)
	route("GET /api/v1/breakdown", "/api/v1/breakdown", s.breakdown)
	route("GET /api/v1/sessions", "/api/v1/sessions", s.sessions)
	route("GET /api/v1/sessions/{id}", "/api/v1/sessions/{id}", s.session)
	route("GET /api/v1/models", "/api/v1/models", s.models)
	route("GET /api/v1/sources", "/api/v1/sources", s.sources)
	route("GET /api/v1/prices", "/api/v1/prices", s.prices)
	route("GET /api/v1/dataset", "/api/v1/dataset", s.dataset)
	route("GET /api/v1/export", "/api/v1/export", s.export)
	route("POST /api/v1/refresh", "/api/v1/refresh", s.refresh)
	return s.guard(mux)
}

// MetricsHandler serves /metrics alone (for --metrics-listen).
func (s *Server) MetricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", s.metrics)
	return mux
}

// AllowedHost implements the DNS-rebinding protection: loopback names (any
// port), the listen host, and --allowed-hosts.
func (s *Server) AllowedHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	if lh, _, err := net.SplitHostPort(s.Config.Listen); err == nil && lh != "" && strings.EqualFold(strings.Trim(lh, "[]"), host) {
		return true
	}
	return slices.ContainsFunc(s.Config.AllowedHosts, func(a string) bool { return strings.EqualFold(a, host) })
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", CSP)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		if !s.AllowedHost(r.Host) {
			writeError(w, http.StatusMisdirectedRequest, "host not allowed")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("X-Seetok-Request") != "1" {
				writeError(w, http.StatusForbidden, "cross-origin request refused")
				return
			}
		}
		if !s.authorized(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		default:
			writeError(w, http.StatusServiceUnavailable, "too many concurrent requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// openRoute reports routes that need no token: the page shell, its assets
// and the health checks.
func openRoute(path string) bool {
	return path == "/" || strings.HasPrefix(path, "/app/") || path == "/healthz" || path == "/readyz"
}

// authorized compares the session token in constant time.
func (s *Server) authorized(r *http.Request) bool {
	if openRoute(r.URL.Path) {
		return true
	}
	got := r.Header.Get("X-Seetok-Token")
	if got == "" && r.URL.Path == "/metrics" {
		got, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	return s.Token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

// NewToken returns 32 random bytes, hex-encoded.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }

func (s *Server) instrument(route string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		defer func() {
			if rec := recover(); rec != nil {
				id := requestID()
				s.Log.Error("request panicked", "component", "server", "route", route, "request_id", id)
				writeError(sw, 500, "internal error (request "+id+")")
			}
			if s.Metrics != nil {
				s.Metrics.Add("seetok_http_requests_total", 1, route, r.Method, strconv.Itoa(sw.code))
				s.Metrics.Observe("seetok_http_request_duration_seconds", time.Since(start).Seconds(), route)
			}
		}()
		h(sw, r)
	})
}

func requestID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) writeJSON(w http.ResponseWriter, code int, v any) {
	data, err := generator.EncodeJSON(v)
	if err != nil {
		// Only the class: the message may quote JSON pointers built from map keys.
		id := requestID()
		s.Log.Error("response encode failed", "component", "server", "request_id", id, "error_class", fmt.Sprintf("%T", err))
		writeError(w, 500, "internal error (request "+id+")")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(data)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	data, _ := json.Marshal(map[string]string{"error": msg})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write(data)
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	id := requestID()
	s.Log.Error("request failed", "component", "server", "path", r.URL.Path, "request_id", id, "error_class", fmt.Sprintf("%T", err))
	writeError(w, 500, "internal error (request "+id+")")
}

func (s *Server) index(w http.ResponseWriter, _ *http.Request) {
	page, err := generator.ServedPage("seetok")
	if err != nil {
		writeError(w, 500, "internal error")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(page)
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	var body []byte
	var ctype string
	switch r.PathValue("asset") {
	case "app.js":
		body, ctype = []byte(web.AppJS()), "text/javascript; charset=utf-8"
	case "app.css":
		body, ctype = []byte(web.AppCSS()), "text/css; charset=utf-8"
	case "icon.svg", "favicon.svg":
		body, ctype = web.Favicon(), "image/svg+xml"
		if r.PathValue("asset") == "icon.svg" {
			body = web.Icon()
		}
	default:
		writeError(w, 404, "not found")
		return
	}
	w.Header().Set("Content-Type", ctype)
	if r.URL.Query().Get("v") == web.AssetHash() {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("ETag", `"`+web.AssetHash()+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Catalog.Meta(r.Context(), "schema_version")
	if err != nil || rep != strconv.Itoa(catalog.SchemaVersion) {
		writeError(w, 503, "catalog not ready")
		return
	}
	s.writeJSON(w, 200, map[string]string{"status": "ready"})
}

func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if s.Metrics != nil {
		_ = s.Metrics.WriteText(w)
	}
}

func (s *Server) tools(w http.ResponseWriter, _ *http.Request) {
	s.writeJSON(w, 200, generator.ToolsOut(nil))
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{
		"mode":                     s.Mode,
		"refresh_interval_seconds": int64(s.Config.RefreshInterval / time.Second),
		"running":                  false,
		"version":                  version.Get().Version,
	}
	if s.Runner != nil {
		id, running := s.Runner.Running()
		out["running"] = running
		if running {
			out["running_snapshot"] = id
		}
		if l := s.Runner.Last(); l != nil {
			fin := l.StartedAt.Add(l.Duration)
			out["last_snapshot"] = map[string]any{"id": l.SnapshotID, "status": l.Status, "trigger": l.Trigger,
				"started_at": l.StartedAt, "finished_at": fin, "events_new": l.EventsNew, "skipped": l.Skipped}
		}
		if s.NextRun != nil {
			if t := s.NextRun(); !t.IsZero() {
				out["next_collection"] = t
			}
		}
	}
	if _, ok := out["last_snapshot"]; !ok {
		if snap, err := s.Catalog.LastSnapshot(r.Context(), model.SnapshotCompleted); err == nil && snap != nil {
			out["last_snapshot"] = map[string]any{"id": snap.ID, "status": snap.Status, "trigger": snap.Trigger,
				"started_at": snap.StartedAt, "finished_at": snap.FinishedAt}
		}
	}
	if rows, err := s.Catalog.Sources(r.Context()); err == nil {
		var src []map[string]any
		for _, x := range rows {
			src = append(src, map[string]any{"id": x.ID, "tool": x.Tool, "status": x.Status, "events": x.Events})
		}
		out["sources"] = src
	}
	s.writeJSON(w, 200, out)
}

// query parsing ------------------------------------------------------------

type query struct {
	f       catalog.Filter
	loc     *time.Location
	tzName  string
	project string // project names mode
}

func list(v string) []string {
	var out []string
	for p := range strings.SplitSeq(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseTime(v string, loc *time.Location, end bool) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	t, err := time.ParseInLocation(time.DateOnly, v, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q (use YYYY-MM-DD or RFC 3339)", v)
	}
	if end {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

func (s *Server) parse(r *http.Request) (query, error) {
	q := r.URL.Query()
	out := query{loc: s.Config.Timezone, tzName: s.Config.TimezoneName, project: s.Config.ServerProjectNames}
	if tz := q.Get("tz"); tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return out, fmt.Errorf("invalid tz %q", tz)
		}
		out.loc, out.tzName = loc, tz
	}
	var err error
	if out.f.From, err = parseTime(q.Get("from"), out.loc, false); err != nil {
		return out, err
	}
	if out.f.To, err = parseTime(q.Get("to"), out.loc, true); err != nil {
		return out, err
	}
	out.f.Tools, out.f.Providers, out.f.Models, out.f.Projects = list(q.Get("tool")), list(q.Get("provider")), list(q.Get("model")), list(q.Get("project"))
	if pn := q.Get("project_names"); pn != "" {
		if !slices.Contains([]string{privacy.ModeHash, privacy.ModeBasename, privacy.ModeFull}, pn) {
			return out, fmt.Errorf("project_names must be hash, basename or full")
		}
		out.project = pn
	}
	return out, nil
}

func (s *Server) rows(ctx context.Context, q query, withSession bool) ([]catalog.Row, error) {
	if aggregate.NeedsEventLevel(q.loc, q.f.From, q.f.To) || !q.f.From.IsZero() && q.f.From.Minute() != 0 || !q.f.To.IsZero() && q.f.To.Minute() != 0 {
		return s.Catalog.Events(ctx, q.f)
	}
	return s.Catalog.Rollups(ctx, q.f, withSession)
}

func (s *Server) costOut(pico int64) map[string]any {
	out := map[string]any{"usd": model.USDFloat(pico), "pico_usd": pico}
	if s.Rate != nil {
		if st := s.Rate(); st.Rate != nil {
			if v, err := currency.Convert(pico, *st.Rate); err == nil {
				out["display"] = map[string]string{"code": st.Rate.Code, "amount": v}
			}
		}
	}
	return out
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	rows, err := s.rows(r.Context(), q, true)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	sum := aggregate.Summarize(rows)
	s.writeJSON(w, 200, map[string]any{"summary": sum, "cost": s.costOut(sum.CostPico), "timezone": q.tzName})
}

func (s *Server) timeseries(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	g, err := aggregate.ParseGranularity(r.URL.Query().Get("granularity"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	by := r.URL.Query().Get("group_by")
	if !aggregate.ValidDimension(by) || by == "session" {
		writeError(w, 400, "group_by must be tool, provider, model or project")
		return
	}
	rows, err := s.rows(r.Context(), q, false)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pts := aggregate.Series(rows, g, q.loc, s.Config.WeekStart, by)
	s.writeJSON(w, 200, map[string]any{"granularity": g, "group_by": by, "timezone": q.tzName, "points": s.named(r.Context(), by, q, pts)})
}

// named replaces project ids by display names in grouped outputs.
func (s *Server) named(ctx context.Context, dim string, q query, pts []aggregate.Point) []map[string]any {
	names := s.projectNames(ctx, q)
	out := make([]map[string]any, 0, len(pts))
	for _, p := range pts {
		m := map[string]any{"start": p.Start, "metrics": p.Metrics}
		if dim != "" {
			m["group"] = p.Group
			if dim == "project" {
				m["name"] = names[p.Group]
			}
		}
		out = append(out, m)
	}
	return out
}

func (s *Server) projectNames(ctx context.Context, q query) map[string]string {
	projects, _ := s.Catalog.Projects(ctx)
	out := map[string]string{}
	for id, p := range projects {
		out[id] = privacy.ProjectName(id, p, q.project, s.Config.Aliases)
	}
	out["unknown"] = privacy.UnknownProject
	return out
}

func (s *Server) breakdown(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	dim := r.URL.Query().Get("dimension")
	if dim == "" || !aggregate.ValidDimension(dim) || dim == "session" {
		writeError(w, 400, "dimension must be tool, provider, model or project")
		return
	}
	rows, err := s.rows(r.Context(), q, true)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	items := aggregate.Breakdown(rows, dim)
	names := s.projectNames(r.Context(), q)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m := map[string]any{"key": it.Key, "metrics": it.Metrics, "sessions": it.Sessions, "cost": s.costOut(it.CostPico)}
		if dim == "project" {
			m["name"] = names[it.Key]
		}
		out = append(out, m)
	}
	s.writeJSON(w, 200, map[string]any{"dimension": dim, "items": out})
}

func page(r *http.Request) (int, int, error) {
	p, ps := 1, 50
	var err error
	if v := r.URL.Query().Get("page"); v != "" {
		if p, err = strconv.Atoi(v); err != nil || p < 1 {
			return 0, 0, errors.New("page must be >= 1")
		}
	}
	if v := r.URL.Query().Get("page_size"); v != "" {
		if ps, err = strconv.Atoi(v); err != nil || ps < 1 || ps > 500 {
			return 0, 0, errors.New("page_size must be between 1 and 500")
		}
	}
	return p, ps, nil
}

func paginate[T any](items []T, p, ps int) []T {
	start := min(len(items), (p-1)*ps)
	return items[start:min(len(items), start+ps)]
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	p, ps, err := page(r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	list, err := s.Catalog.Sessions(r.Context(), q.f)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	switch r.URL.Query().Get("sort") {
	case "", "start":
	case "tokens":
		slices.SortStableFunc(list, func(a, b model.Session) int { return cmp.Compare(b.Tokens.Total(), a.Tokens.Total()) })
	case "cost":
		slices.SortStableFunc(list, func(a, b model.Session) int { return cmp.Compare(b.CostPico, a.CostPico) })
	case "duration":
		slices.SortStableFunc(list, func(a, b model.Session) int {
			return cmp.Compare(b.EndedAt.Sub(b.StartedAt), a.EndedAt.Sub(a.StartedAt))
		})
	default:
		writeError(w, 400, "sort must be start, tokens, cost or duration")
		return
	}
	names := s.projectNames(r.Context(), q)
	items := paginate(list, p, ps)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{"session": it, "project_name": names[it.ProjectID]})
	}
	s.writeJSON(w, 200, map[string]any{"page": p, "page_size": ps, "total": len(list), "items": out})
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	q := query{loc: s.Config.Timezone, f: catalog.Filter{Sessions: []string{id}}}
	rows, err := s.Catalog.Rollups(r.Context(), q.f, true)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if len(rows) == 0 {
		writeError(w, 404, "session not found")
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"id": id, "summary": aggregate.Summarize(rows),
		"models": aggregate.Breakdown(rows, "model"),
		"hourly": aggregate.Series(rows, aggregate.Hour, q.loc, s.Config.WeekStart, ""),
	})
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	ms, err := s.Catalog.Models(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	t := s.Prices()
	out := make([]generator.ModelOut, 0, len(ms))
	for _, m := range ms {
		mo := generator.ModelOut{ModelRow: m}
		if e, ok := t.Lookup(m.Provider, m.Model, time.Now()); ok && m.Billable {
			mo.Entry = generator.EntryFor(e)
		}
		out = append(out, mo)
	}
	s.writeJSON(w, 200, map[string]any{"price_table": t.Version, "models": out})
}

func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Catalog.Sources(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.writeJSON(w, 200, map[string]any{"sources": s.sourceOut(rows)})
}

func (s *Server) sourceOut(rows []catalog.SourceRow) []generator.SourceOut {
	out := make([]generator.SourceOut, 0, len(rows))
	for _, x := range rows {
		so := generator.SourceOut{ID: x.ID, Tool: string(x.Tool), Kind: x.Kind, Origin: string(x.Origin), Status: string(x.Status),
			Format: x.FormatVersion, ToolVersion: x.ToolVersion, LastSeen: x.LastSeenAt, Detail: x.Detail, Events: x.Events,
			LastStats: x.LastStats, TotalStats: x.TotalStats}
		if s.loopbackListen() && x.Path != "" {
			so.PathHint = observability.RedactHome(x.Path) // ~-relative on loopback only
		}
		out = append(out, so)
	}
	return out
}

func (s *Server) prices(w http.ResponseWriter, _ *http.Request) {
	t := s.Prices()
	var entries []*generator.EntryOut
	for _, e := range t.AllEntries() {
		entries = append(entries, generator.EntryFor(&e))
	}
	var st pricing.Status
	if s.PriceStatus != nil {
		st = s.PriceStatus()
	}
	s.writeJSON(w, 200, map[string]any{"version": t.Version, "layers": t.Layers, "published": st, "entries": entries})
}

func (s *Server) payloadOptions(q query, mode string) generator.Options {
	o := generator.Options{
		From: q.f.From, To: q.f.To, Tools: q.f.Tools, ProjectNames: q.project, Aliases: s.Config.Aliases,
		Timezone: q.loc, TimezoneName: q.tzName, WeekStart: s.Config.WeekStart, Currency: s.Config.Currency,
		Prices: s.Prices(), Mode: mode, Offline: s.Config.Offline,
	}
	if s.Rate != nil {
		o.Rate = s.Rate()
	}
	if s.PriceStatus != nil {
		o.PriceStatus = s.PriceStatus()
	}
	return o
}

func (s *Server) dataset(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	p, err := generator.Build(r.Context(), s.Catalog, s.payloadOptions(q, s.Mode))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if rows, err := s.Catalog.Sources(r.Context()); err == nil {
		so := s.sourceOut(rows)
		if len(q.f.Tools) > 0 {
			so = slices.DeleteFunc(so, func(x generator.SourceOut) bool { return !slices.Contains(q.f.Tools, x.Tool) })
		}
		p.Sources = so
	}
	s.writeJSON(w, 200, p)
}

// MaxExport caps the size of /api/v1/export responses.
const MaxExport = 256 << 20

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	q, err := s.parse(r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if r.URL.Query().Get("project_names") == "" {
		q.project = s.Config.ExportProjectNames
	}
	o := s.payloadOptions(q, "export")
	switch r.URL.Query().Get("anonymize") {
	case "", "0", "false":
	case "1", "true":
		o.Anonymize = true
	default:
		writeError(w, 400, "anonymize must be 1 or 0")
		return
	}
	p, err := generator.Build(r.Context(), s.Catalog, o)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	var buf bytes.Buffer
	name := "seetok.json"
	ctype := "application/json; charset=utf-8"
	switch r.URL.Query().Get("format") {
	case "", "json":
		err = generator.WriteJSON(&buf, p)
	case "html":
		name, ctype = "seetok.html", "text/html; charset=utf-8"
		err = generator.WriteHTML(&buf, p)
	default:
		writeError(w, 400, "format must be json or html")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if buf.Len() > MaxExport {
		writeError(w, 413, "export too large; narrow the date range")
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	if ctype[:9] == "text/html" {
		// The export carries its own hash-based CSP; the download must not be
		// rendered in the dashboard's origin.
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	if s.Runner == nil || s.OnRefresh == nil {
		writeError(w, http.StatusMethodNotAllowed, "refresh is available only in watch mode")
		return
	}
	if id, running := s.Runner.Running(); running {
		s.writeJSON(w, http.StatusConflict, map[string]any{"error": "a collection is already running", "snapshot_id": id})
		return
	}
	if l := s.Runner.Last(); l != nil {
		if since := time.Since(l.StartedAt.Add(l.Duration)); since < RefreshCooldown {
			w.Header().Set("Retry-After", strconv.Itoa(int((RefreshCooldown-since).Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "a collection just finished")
			return
		}
	}
	id, err := s.OnRefresh(context.WithoutCancel(r.Context()), "manual")
	if errors.Is(err, pipeline.ErrRunning) {
		s.writeJSON(w, http.StatusConflict, map[string]any{"error": "a collection is already running", "snapshot_id": id})
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.writeJSON(w, http.StatusAccepted, map[string]any{"snapshot_id": id})
}
