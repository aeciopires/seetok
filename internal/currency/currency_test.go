// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package currency

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/netclient"
)

func TestParsePTAX(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "prices", "ptax-2026-12-06.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParsePTAX(data)
	if err != nil {
		t.Fatal(err)
	}
	// Latest bulletin of the committed response (Friday 2026-12-04; weekend skipped).
	if r.PerUSD != "5.69340" || r.Code != "BRL" || r.Source != "bcb-ptax" || r.AsOf.Format(time.DateOnly) != "2026-12-04" {
		t.Fatalf("%+v", r)
	}
	for _, bad := range []string{`{"value":[]}`, `{`, `{"value":[{"cotacaoVenda":"x","dataHoraCotacao":"2026-12-04 13:09:23.81406"}]}`} {
		if _, err := ParsePTAX([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestPTAXURL(t *testing.T) {
	u := PTAXURL(time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	pu, err := url.Parse(u)
	if err != nil || pu.Hostname() != PTAXHost {
		t.Fatal(u)
	}
	q := pu.Query()
	if q.Get("@dataInicial") != "'11-29-2026'" || q.Get("@dataFinalCotacao") != "'12-06-2026'" || q.Get("$format") != "json" {
		t.Fatal(q)
	}
}

func TestConvert(t *testing.T) {
	cases := []struct {
		pico int64
		rate string
		want string
	}{
		{model.PicoPerUSD, "5.5", "5.50"},
		{model.PicoPerUSD / 200, "1", "0.00"}, // 0.005 rounds half-even to 0.00
		{3 * model.PicoPerUSD / 200, "1", "0.02"},
		{1234 * model.PicoPerUSD, "5.69340", "7025.66"},
	}
	for _, c := range cases {
		got, err := Convert(c.pico, model.CurrencyRate{PerUSD: c.rate})
		if err != nil || got != c.want {
			t.Errorf("Convert(%d, %s) = %s %v, want %s", c.pico, c.rate, got, err, c.want)
		}
	}
}

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRateSourcesAndCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data, _ := os.ReadFile(filepath.Join("..", "..", "testdata", "prices", "ptax-2026-12-06.json"))
		calls := 0
		client := netclient.New(netclient.Options{Transport: rt(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data))), Request: r}, nil
		})})
		dir := t.TempDir()
		s := &Service{Display: "BRL", CachePath: filepath.Join(dir, "fx.json"), Interval: 6 * time.Hour, Client: client, Now: time.Now}
		if st := s.Rate(); !st.Missing {
			t.Fatal("rate before any fetch")
		}
		if !s.Due() {
			t.Fatal("not due")
		}
		if err := s.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if st := s.Rate(); st.Rate == nil || st.Rate.PerUSD != "5.69340" {
			t.Fatalf("%+v", st)
		}
		time.Sleep(5 * time.Hour)
		if s.Due() {
			t.Fatal("due before 6 h")
		}
		time.Sleep(2 * time.Hour)
		if !s.Due() {
			t.Fatal("not due after 6 h")
		}
		// User rate overrides PTAX; USD needs no rate; other codes need a user rate.
		s.UserRates = map[string]struct{ PerUSD, AsOf string }{"BRL": {"5.00", "2026-12-01"}}
		if st := s.Rate(); st.Rate.Source != "user" || s.Due() {
			t.Fatal("user rate")
		}
		if st := (&Service{Display: "USD"}).Rate(); st.Rate.PerUSD != "1" {
			t.Fatal("usd")
		}
		if st := (&Service{Display: "EUR"}).Rate(); !st.Missing {
			t.Fatal("EUR without rate")
		}
		if calls != 1 {
			t.Fatalf("calls %d", calls)
		}
	})
}

func FuzzParsePTAX(f *testing.F) {
	f.Add(`{"value":[{"cotacaoVenda":5.1,"dataHoraCotacao":"2026-12-04 13:09:23.81406"}]}`)
	f.Fuzz(func(t *testing.T, s string) { _, _ = ParsePTAX([]byte(s)) })
}
