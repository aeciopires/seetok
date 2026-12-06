// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package currency converts USD costs for display (decision D4): USD needs no
// rate; BRL uses the Banco Central do Brasil PTAX sell rate (6 h cache) unless
// the user set a rate; other ISO 4217 codes need a user rate.
package currency

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/pricing"
)

// PTAXHost is the only host contacted for exchange rates.
const PTAXHost = "olinda.bcb.gov.br"

func init() { netclient.AllowGET(PTAXHost) }

// ErrNoRate means no rate is available for the display currency.
var ErrNoRate = errors.New("no exchange rate available")

// PTAXURL builds the CotacaoDolarPeriodo query for [from, to] (dates in
// MM-DD-YYYY as required by the service).
func PTAXURL(from, to time.Time) string {
	q := url.Values{}
	q.Set("@dataInicial", "'"+from.Format("01-02-2006")+"'")
	q.Set("@dataFinalCotacao", "'"+to.Format("01-02-2006")+"'")
	q.Set("$format", "json")
	q.Set("$select", "cotacaoCompra,cotacaoVenda,dataHoraCotacao")
	return "https://" + PTAXHost + "/olinda/servico/PTAX/versao/v1/odata/" +
		"CotacaoDolarPeriodo(dataInicial=@dataInicial,dataFinalCotacao=@dataFinalCotacao)?" +
		strings.ReplaceAll(q.Encode(), "+", "%20")
}

// ParsePTAX returns the latest bulletin's sell rate from a response.
func ParsePTAX(data []byte) (model.CurrencyRate, error) {
	var resp struct {
		Value []struct {
			Venda jsontext.Value `json:"cotacaoVenda"`
			When  string         `json:"dataHoraCotacao"`
		} `json:"value"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return model.CurrencyRate{}, fmt.Errorf("ptax: malformed response")
	}
	if len(resp.Value) == 0 {
		return model.CurrencyRate{}, errors.New("ptax: no bulletin in the period")
	}
	type b struct {
		rate string
		at   time.Time
	}
	var bs []b
	for _, v := range resp.Value {
		at, err := time.ParseInLocation("2006-01-02 15:04:05.999999999", v.When, saoPaulo())
		if err != nil {
			continue
		}
		r, ok := new(big.Rat).SetString(string(v.Venda))
		if !ok || r.Sign() <= 0 {
			continue
		}
		bs = append(bs, b{rate: string(v.Venda), at: at.UTC()})
	}
	if len(bs) == 0 {
		return model.CurrencyRate{}, errors.New("ptax: no valid bulletin")
	}
	latest := slices.MaxFunc(bs, func(a, c b) int { return a.at.Compare(c.at) })
	return model.CurrencyRate{Code: "BRL", PerUSD: latest.rate, AsOf: latest.at, Source: "bcb-ptax"}, nil
}

func saoPaulo() *time.Location {
	if loc, err := time.LoadLocation("America/Sao_Paulo"); err == nil {
		return loc
	}
	return time.FixedZone("BRT", -3*3600)
}

// cacheFile is fx.cache.json.
type cacheFile struct {
	Rate        model.CurrencyRate `json:"rate"`
	FetchedAt   time.Time          `json:"fetched_at"`
	LastAttempt time.Time          `json:"last_attempt"`
	LastError   string             `json:"last_error,omitempty"`
}

// Service resolves the display rate.
type Service struct {
	Display   string
	UserRates map[string]struct{ PerUSD, AsOf string }
	CachePath string
	Interval  time.Duration
	Client    *netclient.Client
	Now       func() time.Time

	mu sync.Mutex
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Status describes the rate for doctor and the UI.
type Status struct {
	Rate      *model.CurrencyRate `json:"rate,omitempty"`
	FetchedAt time.Time           `json:"fetched_at,omitzero"`
	LastError string              `json:"last_error,omitempty"`
	Missing   bool                `json:"missing"`
}

// Rate returns the rate for the display currency without network access.
func (s *Service) Rate() Status {
	code := strings.ToUpper(s.Display)
	if code == "" || code == "USD" {
		return Status{Rate: &model.CurrencyRate{Code: "USD", PerUSD: "1", Source: "identity"}}
	}
	if u, ok := s.UserRates[code]; ok {
		r := model.CurrencyRate{Code: code, PerUSD: u.PerUSD, Source: "user"}
		if t, err := time.Parse(time.DateOnly, u.AsOf); err == nil {
			r.AsOf = t
		}
		return Status{Rate: &r}
	}
	if code != "BRL" {
		return Status{Missing: true}
	}
	c, err := s.readCache()
	if err != nil || c.Rate.PerUSD == "" {
		st := Status{Missing: true}
		if err == nil {
			st.LastError = c.LastError
		}
		return st
	}
	return Status{Rate: &c.Rate, FetchedAt: c.FetchedAt, LastError: c.LastError}
}

func (s *Service) readCache() (cacheFile, error) {
	var c cacheFile
	data, err := os.ReadFile(s.CachePath)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(data, &c)
	return c, err
}

// Due reports whether the PTAX rate should be refreshed.
func (s *Service) Due() bool {
	if strings.ToUpper(s.Display) != "BRL" {
		return false
	}
	if _, ok := s.UserRates["BRL"]; ok {
		return false
	}
	c, err := s.readCache()
	if err != nil {
		return true
	}
	if c.LastError != "" && s.now().Sub(c.LastAttempt) < time.Hour {
		return false
	}
	return s.now().Sub(c.FetchedAt) >= s.Interval
}

// Refresh fetches the PTAX rate (last 7 days, covering weekends and holidays)
// and writes the cache. On failure the cached rate is kept.
func (s *Service) Refresh(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Client == nil || s.Client.Offline() {
		return netclient.ErrOffline
	}
	c, _ := s.readCache()
	now := s.now()
	c.LastAttempt = now
	data, err := s.Client.Get(ctx, PTAXURL(now.AddDate(0, 0, -7), now), 1<<20)
	var rate model.CurrencyRate
	if err == nil {
		rate, err = ParsePTAX(data)
	}
	if err != nil {
		c.LastError = err.Error()
	} else {
		c.Rate, c.FetchedAt, c.LastError = rate, now, ""
	}
	out, merr := json.Marshal(c)
	if merr != nil {
		return merr
	}
	if werr := pricing.WriteAtomic(s.CachePath, out); werr != nil {
		return werr
	}
	return err
}

// Convert turns pico-USD into a display amount rounded half-even to the
// currency's minor unit (2 decimals), returned as a decimal string.
func Convert(pico int64, rate model.CurrencyRate) (string, error) {
	r, ok := new(big.Rat).SetString(rate.PerUSD)
	if !ok {
		return "", fmt.Errorf("invalid rate %q", rate.PerUSD)
	}
	amount := new(big.Rat).SetFrac64(pico, model.PicoPerUSD)
	amount.Mul(amount, r)
	cents := new(big.Rat).Mul(amount, big.NewRat(100, 1))
	c, err := model.RoundRat(cents)
	if err != nil {
		return "", err
	}
	neg := c < 0
	if neg {
		c = -c
	}
	s := fmt.Sprintf("%d.%02d", c/100, c%100)
	if neg {
		s = "-" + s
	}
	return s, nil
}
