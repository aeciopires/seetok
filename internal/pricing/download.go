// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package pricing

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/aeciopires/seetok/internal/netclient"
)

// The published price table (decision D3): the project's fetchers read the
// official pricing pages in CI and update this file through a reviewed pull
// request; clients download it, never the providers' pages.
const (
	PublishedURL  = "https://raw.githubusercontent.com/aeciopires/seetok/main/internal/pricing/prices.yaml"
	PublishedHost = "raw.githubusercontent.com"
	MaxTableBytes = 2 << 20
	RetryFailed   = 24 * time.Hour
)

func init() { netclient.AllowGET(PublishedHost) }

// retryDelay is the backoff step between download attempts.
var retryDelay = 2 * time.Second

// ErrDowngrade rejects a published table older than the one in use.
var ErrDowngrade = errors.New("published table is older than the one in use")

// DownloadState is stored next to the cache (prices.cache.meta.json).
type DownloadState struct {
	Version      string    `json:"version,omitempty"`
	ETag         string    `json:"etag,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	DownloadedAt time.Time `json:"downloaded_at,omitzero"` // last successful check (200 or 304)
	LastAttempt  time.Time `json:"last_attempt,omitzero"`
	LastError    string    `json:"last_error,omitempty"`
}

// Status describes the table in use for doctor, prices show and the UI.
type Status struct {
	Version      string    `json:"version"`
	Source       string    `json:"source"` // embedded | downloaded
	DownloadedAt time.Time `json:"downloaded_at,omitzero"`
	LastAttempt  time.Time `json:"last_attempt,omitzero"`
	LastError    string    `json:"last_error,omitempty"`
	CacheAgeNS   int64     `json:"cache_age_ns,omitzero"` // int64: json/v2 has no default time.Duration format
}

// Store manages the layers on disk: embedded table, downloaded cache and the
// user's overrides.
type Store struct {
	CachePath string // <data dir>/prices.cache.yaml
	UserPath  string // <config dir>/prices.yaml
	URL       string // default PublishedURL
	Interval  time.Duration
	Client    *netclient.Client
	Log       *slog.Logger
	Now       func() time.Time

	mu sync.Mutex
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) metaPath() string { return s.CachePath + ".meta.json" }

// ReadState returns the download state (zero when absent).
func (s *Store) ReadState() DownloadState {
	var st DownloadState
	if data, err := os.ReadFile(s.metaPath()); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func (s *Store) writeState(st DownloadState) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeAtomic(s.metaPath(), data)
}

// EmbeddedVersion returns the version of the table built into the binary.
func EmbeddedVersion() string {
	f, _, _ := ParseFile(embeddedYAML, LayerEmbedded)
	return f.Version
}

// Load builds the effective table. The downloaded cache is used only when its
// version is newer than the embedded one.
func (s *Store) Load() (*Table, error) {
	ef, emb, err := ParseFile(embeddedYAML, LayerEmbedded)
	if err != nil {
		return nil, fmt.Errorf("embedded price table: %w", err)
	}
	layers := map[string][]Entry{LayerEmbedded: emb}
	infos := []LayerInfo{{Name: LayerEmbedded, Source: "built into this binary", SHA256: HashBytes(embeddedYAML), Entries: len(emb)}}
	version := ef.Version
	if s.CachePath != "" {
		if data, err := os.ReadFile(s.CachePath); err == nil {
			cf, ce, err := ParseFile(data, LayerFetched)
			switch {
			case err != nil:
				s.logWarn("ignoring an unreadable price cache", err)
			case CompareVersions(cf.Version, ef.Version) > 0:
				layers[LayerFetched], version = ce, cf.Version
				infos = append(infos, LayerInfo{Name: LayerFetched, Source: "published table " + cf.Version,
					RetrievedAt: s.ReadState().DownloadedAt, SHA256: HashBytes(data), Entries: len(ce)})
			}
		}
	}
	if s.UserPath != "" {
		data, err := os.ReadFile(s.UserPath)
		switch {
		case err == nil:
			_, ue, err := ParseFile(data, LayerUser)
			if err != nil {
				return nil, fmt.Errorf("user prices %s: %w", s.UserPath, err)
			}
			layers[LayerUser] = ue
			infos = append(infos, LayerInfo{Name: LayerUser, Source: "prices.yaml", SHA256: HashBytes(data), Entries: len(ue)})
		case !errors.Is(err, os.ErrNotExist):
			return nil, err
		}
	}
	return NewTable(version, layers, infos), nil
}

// Status reports the published table in use and the download state.
func (s *Store) Status() Status {
	st := s.ReadState()
	out := Status{Version: EmbeddedVersion(), Source: LayerEmbedded, DownloadedAt: st.DownloadedAt, LastAttempt: st.LastAttempt, LastError: st.LastError}
	if st.Version != "" && CompareVersions(st.Version, out.Version) > 0 {
		if _, err := os.Stat(s.CachePath); err == nil {
			out.Version, out.Source = st.Version, "downloaded"
		}
	}
	if !st.DownloadedAt.IsZero() {
		out.CacheAgeNS = int64(s.now().Sub(st.DownloadedAt))
	}
	return out
}

func (s *Store) logWarn(msg string, err error) {
	if s.Log != nil {
		s.Log.Warn(msg, "component", "pricing", "error", err.Error())
	}
}

// Due reports whether the published table should be downloaded: never
// checked, last check older than the interval, or a failure more than 24 h ago.
func (s *Store) Due() bool {
	st := s.ReadState()
	now := s.now()
	switch {
	case st.LastError != "" && now.Sub(st.LastAttempt) < RetryFailed:
		return false
	case st.DownloadedAt.IsZero():
		return true
	}
	return now.Sub(st.DownloadedAt) >= s.Interval
}

// DownloadResult reports one download.
type DownloadResult struct {
	Version     string `json:"version"`
	Updated     bool   `json:"updated"`
	NotModified bool   `json:"not_modified"`
}

// Download fetches the published table (If-None-Match with the cached ETag),
// validates it and writes the cache atomically. On failure the previous cache
// (or the embedded table) stays in use and the error is recorded.
func (s *Store) Download(ctx context.Context) (DownloadResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Client == nil || s.Client.Offline() {
		return DownloadResult{}, netclient.ErrOffline
	}
	st := s.ReadState()
	st.LastAttempt = s.now()
	res, err := s.download(ctx, &st)
	if err != nil {
		st.LastError = err.Error()
		s.logWarn("price table could not be updated", err)
	} else {
		st.LastError, st.DownloadedAt = "", s.now()
	}
	if werr := s.writeState(st); werr != nil && err == nil {
		err = werr
	}
	return res, err
}

func (s *Store) download(ctx context.Context, st *DownloadState) (DownloadResult, error) {
	etag := st.ETag
	if _, err := os.Stat(s.CachePath); err != nil {
		etag = "" // cache gone (self-healing): download in full
	}
	var resp netclient.Response
	var err error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return DownloadResult{}, ctx.Err()
			case <-time.After(time.Duration(attempt) * retryDelay):
			}
		}
		resp, err = s.Client.GetConditional(ctx, cmpOr(s.URL, PublishedURL), etag, MaxTableBytes)
		if err == nil || errors.Is(err, netclient.ErrTooLarge) || errors.Is(err, netclient.ErrOffline) {
			break
		}
	}
	if err != nil {
		return DownloadResult{}, err
	}
	if resp.NotModified {
		return DownloadResult{Version: st.Version, NotModified: true}, nil
	}
	f, entries, err := ParseFile(resp.Body, LayerFetched)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("published table rejected: %w", err)
	}
	if err := ValidateTable(entries); err != nil {
		return DownloadResult{}, fmt.Errorf("published table rejected: %w", err)
	}
	if f.Version == "" || CompareVersions(f.Version, EmbeddedVersion()) < 0 || (st.Version != "" && CompareVersions(f.Version, st.Version) < 0) {
		return DownloadResult{}, fmt.Errorf("%w (%s)", ErrDowngrade, f.Version)
	}
	if err := writeAtomic(s.CachePath, resp.Body); err != nil {
		return DownloadResult{}, err
	}
	updated := f.Version != st.Version
	st.Version, st.ETag, st.SHA256 = f.Version, resp.ETag, HashBytes(resp.Body)
	return DownloadResult{Version: f.Version, Updated: updated}, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ValidateTable accepts a published table only if it is non-empty, every
// price is positive and each entry has the required token prices (same code
// in CI and in the client).
func ValidateTable(entries []Entry) error {
	if len(entries) == 0 {
		return errors.New("no prices")
	}
	for _, e := range entries {
		if e.Input <= 0 || e.Output <= 0 {
			return fmt.Errorf("%s/%s: non-positive token price", e.Provider, e.Model)
		}
		for _, p := range []*int64{e.CacheRead, e.CacheWrite5m, e.CacheWrite1h} {
			if p != nil && *p <= 0 {
				return fmt.Errorf("%s/%s: non-positive cache price", e.Provider, e.Model)
			}
		}
	}
	return nil
}

// Validate is the CI check of one provider's fetched prices: it also rejects
// a result where a model of the current file disappeared.
func Validate(provider string, got, prev []Entry) error {
	if err := ValidateTable(got); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, e := range got {
		if e.Provider != provider {
			return fmt.Errorf("entry for provider %q in %q fetcher", e.Provider, provider)
		}
		seen[e.Model] = true
	}
	for _, p := range prev {
		if p.Provider == provider && p.EffectiveTo == nil && !seen[p.Model] {
			return fmt.Errorf("model %s disappeared from the page; keeping the current prices", p.Model)
		}
	}
	return nil
}

// MergeHistory replaces the open entries of a provider with got. When a
// model's prices changed, the previous entry is closed at now and the new one
// starts at now, so older events keep the prices of their date.
func MergeHistory(all []Entry, provider string, got []Entry, now time.Time) ([]Entry, int) {
	var out []Entry
	open := map[string]Entry{}
	for _, e := range all {
		if e.Provider == provider && e.EffectiveTo == nil {
			open[e.Model] = e
			continue
		}
		out = append(out, e)
	}
	changed := 0
	for _, g := range got {
		old, ok := open[g.Model]
		switch {
		case !ok:
			out = append(out, g)
			changed++
		case old.SamePrices(&g):
			g.EffectiveFrom, g.RetrievedAt = old.EffectiveFrom, old.RetrievedAt
			out = append(out, g)
		default:
			old.EffectiveTo = new(now)
			g.EffectiveFrom = now
			out = append(out, old, g)
			changed++
		}
	}
	return out, changed
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// WriteAtomic is exported for the currency cache and the dev tools.
func WriteAtomic(path string, data []byte) error { return writeAtomic(path, data) }
