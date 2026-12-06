// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package pricing_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/testutil"
)

func ev(provider, m string, tk model.TokenCounts) *model.UsageEvent {
	return &model.UsageEvent{Provider: provider, Model: m, Tokens: tk, Timestamp: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
}

func TestCost(t *testing.T) {
	tbl := testutil.FixtureTable(t)
	cases := []struct {
		name   string
		e      *model.UsageEvent
		cost   int64
		status model.PriceStatus
	}{
		{"input+output", ev("anthropic", "claude-opus-5-5", model.TokenCounts{Input: 1_000_000, Output: 1_000_000, ReasoningInOutput: true}), 24 * model.PicoPerUSD, model.PricePriced},
		{"cache types", ev("anthropic", "claude-opus-5-5", model.TokenCounts{CacheRead: 1_000_000, CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000, CacheWriteTTLKnown: true}), (2*model.PicoPerUSD)/10 + 13*model.PicoPerUSD, model.PricePriced},
		{"reasoning separate is billed", ev("anthropic", "claude-opus-5-5", model.TokenCounts{Output: 1, Reasoning: 1}), 40_000_000, model.PricePriced},
		{"reasoning inside output not added", ev("anthropic", "claude-opus-5-5", model.TokenCounts{Output: 1, Reasoning: 1, ReasoningInOutput: true}), 20_000_000, model.PricePriced},
		{"tier below threshold", ev("anthropic", "claude-haiku-5-5", model.TokenCounts{Input: 100_000}), 100_000 * 100_000, model.PricePriced},
		{"tier above threshold", ev("anthropic", "claude-haiku-5-5", model.TokenCounts{Input: 100_001}), 100_001 * 500_000, model.PricePriced},
		{"tier counts cache in prompt", ev("anthropic", "claude-haiku-5-5", model.TokenCounts{Input: 1, CacheRead: 100_000}), 500_000 + 100_000*50_000, model.PricePriced},
		{"unknown model", ev("anthropic", "claude-unknown-9", model.TokenCounts{Input: 1}), -1, model.PriceUnknownModel},
		{"missing cache price is partial", ev("google", "gemini-3.1-pro-preview", model.TokenCounts{Input: 1, CacheWrite5m: 10}), 2_000_000, model.PricePartial},
		{"date suffix normalized", ev("anthropic", "claude-sonnet-4-5-20250929", model.TokenCounts{Input: 1}), 3_000_000, model.PricePriced},
		{"provider prefix", ev("unknown", "anthropic/claude-sonnet-4-5", model.TokenCounts{Input: 1}), 3_000_000, model.PricePriced},
		{"unique model without provider", ev("unknown", "gpt-5.4", model.TokenCounts{Input: 1}), 2_500_000, model.PricePriced},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tbl.Price(c.e)
			if c.e.PriceStatus != c.status {
				t.Fatalf("status %s, want %s", c.e.PriceStatus, c.status)
			}
			if c.cost < 0 {
				if c.e.CostPicoUSD != nil {
					t.Fatal("unknown model got a cost")
				}
				return
			}
			if c.e.CostPicoUSD == nil || *c.e.CostPicoUSD != c.cost {
				t.Fatalf("cost %v, want %d", c.e.CostPicoUSD, c.cost)
			}
		})
	}
}

func TestModifiers(t *testing.T) {
	tbl := testutil.FixtureTable(t)
	base := model.TokenCounts{Input: 1_000_000}
	e := ev("anthropic", "claude-opus-5-5", base)
	e.Speed, e.Geo, e.ServiceTier = "fast", "us", "standard"
	tbl.Price(e)
	if *e.CostPicoUSD != 4*model.PicoPerUSD*22/10 || e.PriceStatus != model.PricePriced {
		t.Fatalf("fast+us: %d %s", *e.CostPicoUSD, e.PriceStatus)
	}
	e = ev("anthropic", "claude-opus-5-5", base)
	e.Speed = "turbo"
	tbl.Price(e)
	if e.PriceStatus != model.PricePartial || *e.CostPicoUSD != 4*model.PicoPerUSD {
		t.Fatalf("unknown modifier: %d %s", *e.CostPicoUSD, e.PriceStatus)
	}
	e = ev("anthropic", "claude-opus-5-5", model.TokenCounts{})
	e.ServerTools.WebSearch = 3
	tbl.Price(e)
	if *e.CostPicoUSD != 3*model.PicoPerUSD/100 {
		t.Fatalf("web search: %d", *e.CostPicoUSD)
	}
}

func TestNotBillableKeepsNilCost(t *testing.T) {
	tbl := testutil.FixtureTable(t)
	e := ev("anthropic", "claude-opus-5-5", model.TokenCounts{Input: 10})
	e.PriceStatus = model.PriceNotBillable
	tbl.Price(e)
	if e.CostPicoUSD != nil || e.PriceStatus != model.PriceNotBillable {
		t.Fatal("activity event priced")
	}
}

func TestEffectiveDatesAndLayers(t *testing.T) {
	y := `entries:
  - {provider: x, model: m, input: "1", output: "1", effective_to: "2026-06-01"}
  - {provider: x, model: m, input: "2", output: "2", effective_from: "2026-06-01"}
`
	_, es, err := pricing.ParseFile([]byte(y), pricing.LayerFetched)
	testutil.Must(t, err)
	_, us, err := pricing.ParseFile([]byte("entries:\n  - {provider: x, model: n, input: \"9\", output: \"9\"}\n"), pricing.LayerUser)
	testutil.Must(t, err)
	tbl := pricing.NewTable("v1", map[string][]pricing.Entry{pricing.LayerFetched: es, pricing.LayerUser: us},
		[]pricing.LayerInfo{{Name: pricing.LayerFetched, SHA256: "aaaaaaaaaa", Entries: 2}, {Name: pricing.LayerUser, SHA256: "bbbbbbbbbb", Entries: 1}})
	before, _ := tbl.Lookup("x", "m", time.Date(2026, 5, 31, 23, 59, 59, 0, time.UTC))
	at, _ := tbl.Lookup("x", "m", time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	if before.Input != 1_000_000 || at.Input != 2_000_000 {
		t.Fatalf("effective dates: %d %d", before.Input, at.Input)
	}
	if tbl.Version != "v1+bbbbbbbb" {
		t.Errorf("version %s", tbl.Version)
	}
	if e, ok := tbl.Lookup("x", "n", time.Now()); !ok || e.Layer != pricing.LayerUser {
		t.Error("user layer")
	}
}

func TestParseFileStrict(t *testing.T) {
	for _, bad := range []string{
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", colour: red}\n",
		"entries:\n  - {provider: x, model: m, input: \"-1\", output: \"1\"}\n",
		"entries:\n  - {model: m, input: \"1\", output: \"1\"}\n",
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", modifiers: {speed: {fast: \"zero\"}}}\n",
	} {
		if _, _, err := pricing.ParseFile([]byte(bad), pricing.LayerUser); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestEmbeddedSnapshotParses(t *testing.T) {
	f, es, err := pricing.ParseFile(pricing.Embedded(), pricing.LayerEmbedded)
	testutil.Must(t, err)
	if f.Version == "" || len(es) < 30 {
		t.Fatalf("embedded table: version %q, %d entries", f.Version, len(es))
	}
	for _, e := range es {
		if e.SourceURL == "" || e.RetrievedAt.IsZero() {
			t.Errorf("%s/%s lacks source or date", e.Provider, e.Model)
		}
	}
}

func TestValidateAndMerge(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := pricing.Entry{Provider: "p", Model: "a", Input: 1, Output: 1}
	b := pricing.Entry{Provider: "p", Model: "b", Input: 1, Output: 1}
	if err := pricing.Validate("p", nil, nil); err == nil {
		t.Error("empty accepted")
	}
	if err := pricing.Validate("p", []pricing.Entry{a}, []pricing.Entry{a, b}); err == nil {
		t.Error("disappearing model accepted")
	}
	if err := pricing.Validate("p", []pricing.Entry{{Provider: "p", Model: "z", Input: 0, Output: 1}}, nil); err == nil {
		t.Error("zero price accepted")
	}
	if err := pricing.Validate("q", []pricing.Entry{a}, nil); err == nil {
		t.Error("entry of another provider accepted")
	}
	changed := a
	changed.Input = 2
	out, n := pricing.MergeHistory([]pricing.Entry{a, b}, "p", []pricing.Entry{changed, b}, now)
	if n != 1 || len(out) != 3 {
		t.Fatalf("merge: %d changed, %d entries", n, len(out))
	}
	tbl := pricing.NewTable("v", map[string][]pricing.Entry{pricing.LayerFetched: out}, nil)
	old, _ := tbl.Lookup("p", "a", now.Add(-time.Hour))
	cur, _ := tbl.Lookup("p", "a", now)
	if old.Input != 1 || cur.Input != 2 {
		t.Fatalf("history: old %d new %d", old.Input, cur.Input)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"2026-12-06.1", "2026-12-06.2", -1}, {"2026-12-06.10", "2026-12-06.9", 1}, {"2026-12-07.1", "2026-12-06.9", 1}, {"2026-12-06.1", "2026-12-06.1", 0}}
	for _, c := range cases {
		if got := pricing.CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s = %d", c.a, c.b, got)
		}
	}
}

// published serves a table and counts requests; etag enables 304 answers.
type published struct {
	body  string
	etag  string
	code  int
	calls int
}

func (p *published) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	h := http.Header{}
	if r.URL.Hostname() != pricing.PublishedHost {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Header: h, Request: r}, nil
	}
	if p.code != 0 {
		return &http.Response{StatusCode: p.code, Body: io.NopCloser(strings.NewReader("")), Header: h, Request: r}, nil
	}
	if p.etag != "" && r.Header.Get("If-None-Match") == p.etag {
		return &http.Response{StatusCode: http.StatusNotModified, Body: io.NopCloser(strings.NewReader("")), Header: h, Request: r}, nil
	}
	h.Set("ETag", p.etag)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(p.body)), Header: h, Request: r}, nil
}

func newer(t *testing.T, version string) string {
	t.Helper()
	s := strings.Replace(string(pricing.Embedded()), "version: "+pricing.EmbeddedVersion(), "version: "+version, 1)
	return strings.Replace(s, `model: claude-opus-5-5
    aliases:
      - claude-opus-5.5
    input: "4"`, `model: claude-opus-5-5
    aliases:
      - claude-opus-5.5
    input: "4.5"`, 1)
}

func store(t *testing.T, tr http.RoundTripper) *pricing.Store {
	return &pricing.Store{CachePath: filepath.Join(t.TempDir(), "prices.cache.yaml"), Interval: 720 * time.Hour,
		Client: netclient.New(netclient.Options{Transport: tr}), Now: time.Now}
}

// TestDownloadCache: no download before 30 days, download after, 304 handled,
// retry after 24 h on failure.
func TestDownloadCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pub := &published{body: newer(t, "2099-01-01.1"), etag: `"v1"`}
		s := store(t, pub)
		if !s.Due() {
			t.Fatal("empty cache must be due")
		}
		res, err := s.Download(context.Background())
		if err != nil || !res.Updated || res.Version != "2099-01-01.1" {
			t.Fatalf("%+v %v", res, err)
		}
		tbl, err := s.Load()
		testutil.Must(t, err)
		e, _ := tbl.Lookup("anthropic", "claude-opus-5-5", time.Now())
		if tbl.Version != "2099-01-01.1" || e.Input != 4_500_000 || e.Layer != pricing.LayerFetched {
			t.Fatalf("downloaded layer not used: %s %+v", tbl.Version, e)
		}
		if st := s.Status(); st.Source != "downloaded" || st.Version != "2099-01-01.1" {
			t.Fatalf("%+v", st)
		}
		time.Sleep(719 * time.Hour)
		if s.Due() {
			t.Fatal("due before 30 days")
		}
		time.Sleep(2 * time.Hour)
		if !s.Due() {
			t.Fatal("not due after 30 days")
		}
		res, err = s.Download(context.Background())
		if err != nil || !res.NotModified {
			t.Fatalf("expected 304: %+v %v", res, err)
		}
		// A failure keeps the cache and waits 24 h.
		pub.code = 500
		time.Sleep(721 * time.Hour)
		if _, err := s.Download(context.Background()); err == nil {
			t.Fatal("failure not reported")
		}
		if s.Due() {
			t.Fatal("retried before 24 h")
		}
		time.Sleep(25 * time.Hour)
		if !s.Due() {
			t.Fatal("not retried after 24 h")
		}
		if tbl, _ := s.Load(); tbl.Version != "2099-01-01.1" {
			t.Fatal("cache lost after a failure")
		}
		if st := s.Status(); st.LastError == "" {
			t.Fatal("error not recorded")
		}
	})
}

func TestDownloadRejections(t *testing.T) {
	defer pricing.SetRetryDelay(time.Millisecond)()
	cases := map[string]*published{
		"older than embedded": {body: newer(t, "2000-01-01.1")},
		"malformed":           {body: "entries: [oops"},
		"unknown key":         {body: "version: 2099-01-01.1\ncolour: red\nentries: []\n"},
		"empty":               {body: "version: 2099-01-01.1\nentries: []\n"},
		"negative price":      {body: "version: 2099-01-01.1\nentries:\n  - {provider: x, model: y, input: \"-1\", output: \"1\"}\n"},
		"oversized":           {body: strings.Repeat("#", pricing.MaxTableBytes+1)},
		"not found":           {code: 404},
	}
	for name, pub := range cases {
		t.Run(name, func(t *testing.T) {
			s := store(t, pub)
			if _, err := s.Download(context.Background()); err == nil {
				t.Fatal("accepted")
			}
			if tbl, _ := s.Load(); tbl.Version != pricing.EmbeddedVersion() {
				t.Fatal("rejected table in use")
			}
		})
	}
	// A newer cache never goes back to an older published table.
	s := store(t, &published{body: newer(t, "2099-01-02.1")})
	testutil.Must(t, func() error { _, err := s.Download(context.Background()); return err }())
	s.Client = netclient.New(netclient.Options{Transport: &published{body: newer(t, "2099-01-01.1")}})
	if _, err := s.Download(context.Background()); !errors.Is(err, pricing.ErrDowngrade) {
		t.Fatalf("downgrade: %v", err)
	}
}

func TestDownloadOfflineAndSelfHealing(t *testing.T) {
	pub := &published{body: newer(t, "2099-01-01.1"), etag: `"e"`}
	off := &pricing.Store{CachePath: filepath.Join(t.TempDir(), "c.yaml"), Interval: time.Hour, Client: netclient.New(netclient.Options{Offline: true, Transport: pub})}
	if _, err := off.Download(context.Background()); !errors.Is(err, netclient.ErrOffline) || pub.calls != 0 {
		t.Fatalf("offline: %v, %d calls", err, pub.calls)
	}
	s := store(t, pub)
	testutil.Must(t, func() error { _, err := s.Download(context.Background()); return err }())
	// The cache is deleted (self-healing): the next download ignores the ETag.
	os.Remove(s.CachePath)
	res, err := s.Download(context.Background())
	if err != nil || res.NotModified {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(s.CachePath); err != nil {
		t.Fatal("cache not recreated")
	}
}

func TestStoreUserLayerAndCorruptCache(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache.yaml")
	user := filepath.Join(dir, "prices.yaml")
	os.WriteFile(cache, []byte("entries: [oops"), 0o600)
	s := &pricing.Store{CachePath: cache, UserPath: user}
	tbl, err := s.Load()
	if err != nil || len(tbl.Entries(pricing.LayerFetched)) != 0 || tbl.Version != pricing.EmbeddedVersion() {
		t.Fatal("a corrupt cache must be ignored", err)
	}
	os.WriteFile(user, []byte("entries:\n  - {provider: x}\n"), 0o600)
	if _, err := s.Load(); err == nil {
		t.Error("invalid user prices accepted")
	}
	os.WriteFile(user, []byte("entries:\n  - {provider: x, model: y, input: \"1\", output: \"2\"}\n"), 0o600)
	tbl, err = s.Load()
	if err != nil || len(tbl.Entries(pricing.LayerUser)) != 1 || !strings.HasPrefix(tbl.Version, pricing.EmbeddedVersion()+"+") {
		t.Fatal(tbl.Version, err)
	}
	// An older cache is not used.
	os.WriteFile(cache, []byte(newer(t, "2000-01-01.1")), 0o600)
	if tbl, _ := s.Load(); len(tbl.Entries(pricing.LayerFetched)) != 0 {
		t.Fatal("older cache used")
	}
}

func FuzzParseFile(f *testing.F) {
	f.Add(string(pricing.Embedded()))
	f.Add("entries: []")
	f.Add("entries: !00 00")
	f.Fuzz(func(t *testing.T, s string) {
		_, _, _ = pricing.ParseFile([]byte(s), pricing.LayerUser)
	})
}

// TestParseFileDecoderPanic: a decoder panic (go-yaml v1.19.2 on a custom
// tag over a sequence) becomes an error instead of crashing the binary.
func TestParseFileDecoderPanic(t *testing.T) {
	if _, _, err := pricing.ParseFile([]byte("entries: !00 00"), pricing.LayerUser); err == nil {
		t.Fatal("want an error")
	}
}

// TestMarshalRoundTrip: the published file survives a write and a read with
// tiers, modifiers, web search, aliases and price history.
func TestMarshalRoundTrip(t *testing.T) {
	_, es, err := pricing.ParseFile(pricing.Embedded(), pricing.LayerEmbedded)
	testutil.Must(t, err)
	when := time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)
	changed := es[0]
	changed.Input++
	es, n := pricing.MergeHistory(es, es[0].Provider, append([]pricing.Entry{changed}, es[1:]...), when)
	if n == 0 {
		t.Fatal("no history entry")
	}
	data, err := pricing.MarshalFile(pricing.File{Version: "2026-06-01.1"}, es)
	testutil.Must(t, err)
	f, back, err := pricing.ParseFile(data, pricing.LayerFetched)
	testutil.Must(t, err)
	if f.Version != "2026-06-01.1" || len(back) != len(es) {
		t.Fatalf("version %s, %d of %d entries", f.Version, len(back), len(es))
	}
	again, _ := pricing.MarshalFile(f, back)
	if string(again) != string(data) {
		t.Fatal("round trip is not stable")
	}
	tbl := pricing.NewTable(f.Version, map[string][]pricing.Entry{pricing.LayerFetched: back}, nil)
	if len(tbl.AllEntries()) != len(back) {
		t.Fatal("AllEntries")
	}
	before, _ := tbl.Lookup(changed.Provider, changed.Model, when.Add(-time.Minute))
	after, _ := tbl.Lookup(changed.Provider, changed.Model, when)
	if before.Input+1 != after.Input {
		t.Fatalf("history lost: %d %d", before.Input, after.Input)
	}
	if e, ok := tbl.Lookup("anthropic", "claude-opus-5.5", time.Now()); !ok || e.Model != "claude-opus-5-5" {
		t.Fatal("alias lookup")
	}
	p := filepath.Join(t.TempDir(), "sub", "f.yaml")
	testutil.Must(t, pricing.WriteAtomic(p, data))
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	for _, bad := range []string{
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", effective_from: \"yesterday\"}\n",
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", effective_to: \"soon\"}\n",
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", retrieved_at: \"x\"}\n",
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", web_search_per_1k: \"ten\"}\n",
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", tiers: [{above_input_tokens: 1, input: \"x\", output: \"1\"}]}\n",
		"entries:\n  - {provider: x, model: m, input: \"1\", output: \"1\", cache_read: \"-2\"}\n",
	} {
		if _, _, err := pricing.ParseFile([]byte(bad), pricing.LayerUser); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
