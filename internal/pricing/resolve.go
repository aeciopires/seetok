// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package pricing

import (
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/model"
)

// NormalizeModel turns a model id as written by a tool into a pricing key
// (see model.NormalizeModelID).
func NormalizeModel(m string) string { return model.NormalizeModelID(m) }

// SplitProvider splits "provider/model" ids. It returns ("", m) when there is
// no prefix.
func SplitProvider(m string) (string, string) {
	if p, rest, ok := strings.Cut(m, "/"); ok && p != "" && rest != "" {
		return p, rest
	}
	return "", m
}

// Lookup resolves the entry for a provider/model at time at. Order (plan 7.7):
// user override -> exact (provider, model) -> alias -> model without provider
// (only if unique) -> provider-prefixed form -> unknown.
func (t *Table) Lookup(provider, modelID string, at time.Time) (*Entry, bool) {
	provider = strings.ToLower(provider)
	m := NormalizeModel(modelID)
	if p, rest := SplitProvider(m); p != "" {
		if provider == "" || provider == "unknown" {
			provider = p
		}
		m = NormalizeModel(rest)
	}
	for _, layer := range []string{LayerUser, LayerFetched, LayerEmbedded} {
		entries := t.layers[layer]
		// exact
		for i := range entries {
			e := &entries[i]
			if e.Provider == provider && e.Model == m && e.Covers(at) {
				return e, true
			}
		}
		// alias
		for i := range entries {
			e := &entries[i]
			if e.Provider == provider && e.Covers(at) && contains(e.Aliases, m) {
				return e, true
			}
		}
		// model without provider, only if unique across providers
		if provider == "" || provider == "unknown" || !t.hasProvider(provider) {
			var found *Entry
			providers := map[string]bool{}
			for i := range entries {
				e := &entries[i]
				if (e.Model == m || contains(e.Aliases, m)) && e.Covers(at) {
					providers[e.Provider] = true
					found = e
				}
			}
			if len(providers) == 1 {
				return found, true
			}
		}
	}
	return nil, false
}

func (t *Table) hasProvider(p string) bool {
	for _, es := range t.layers {
		for i := range es {
			if es[i].Provider == p {
				return true
			}
		}
	}
	return false
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// neutral modifier values never change a price.
var neutral = map[string]bool{"": true, "standard": true, "default": true, "global": true, "auto": true, "not_available": true}

func parseMultiplier(s string) (*big.Rat, error) {
	r, ok := new(big.Rat).SetString(strings.TrimSuffix(strings.TrimSpace(s), "x"))
	if !ok || r.Sign() <= 0 {
		return nil, fmt.Errorf("invalid multiplier %q", s)
	}
	return r, nil
}

// Price fills CostPicoUSD, PriceStatus and PriceTableVersion of an event.
// Events marked not_billable by their collector keep a nil cost.
func (t *Table) Price(ev *model.UsageEvent) {
	ev.PriceTableVersion = t.Version
	if ev.PriceStatus == model.PriceNotBillable {
		ev.CostPicoUSD = nil
		return
	}
	e, ok := t.Lookup(ev.Provider, ev.Model, ev.Timestamp)
	if !ok {
		ev.CostPicoUSD, ev.PriceStatus = nil, model.PriceUnknownModel
		return
	}
	cost, status := Cost(e, ev)
	ev.CostPicoUSD, ev.PriceStatus = &cost, status
}

// Cost computes the cost of an event with an entry (plan 7.7 formula).
func Cost(e *Entry, ev *model.UsageEvent) (int64, model.PriceStatus) {
	tk := ev.Tokens
	in, out, cr, cw5, cw1h := e.Input, e.Output, e.CacheRead, e.CacheWrite5m, e.CacheWrite1h
	prompt := tk.PromptInput()
	for _, tier := range e.Tiers {
		if prompt > tier.AboveInputTokens {
			in, out, cr, cw5, cw1h = tier.Input, tier.Output, tier.CacheRead, tier.CacheWrite5m, tier.CacheWrite1h
		}
	}
	status := model.PricePriced
	sum := new(big.Int)
	add := func(count int64, price *int64) {
		if count == 0 {
			return
		}
		if price == nil {
			status = model.PricePartial
			return
		}
		sum.Add(sum, new(big.Int).Mul(big.NewInt(count), big.NewInt(*price)))
	}
	add(tk.Input, &in)
	add(tk.BilledOutput(), &out)
	add(tk.CacheRead, cr)
	if !tk.CacheWriteTTLKnown && cw5 == nil {
		// Unknown TTL is priced at the short-TTL rate; fall back to the
		// long-TTL rate when the entry only has that one.
		cw5 = cw1h
	}
	add(tk.CacheWrite5m, cw5)
	add(tk.CacheWrite1h, cw1h)

	mult := big.NewRat(1, 1)
	for attr, val := range map[string]string{"service_tier": ev.ServiceTier, "speed": ev.Speed, "inference_geo": ev.Geo} {
		val = strings.ToLower(val)
		if neutral[val] {
			continue
		}
		ms, ok := e.Modifiers[attr][val]
		if !ok {
			status = model.PricePartial
			continue
		}
		r, err := parseMultiplier(ms)
		if err != nil {
			status = model.PricePartial
			continue
		}
		mult.Mul(mult, r)
	}
	total := new(big.Rat).Mul(new(big.Rat).SetInt(sum), mult)
	if ws := ev.ServerTools.WebSearch; ws > 0 {
		if e.WebSearchPer1k == nil {
			status = model.PricePartial
		} else {
			// ceil(ws * price_per_1k / 1000)
			n := new(big.Int).Mul(big.NewInt(ws), big.NewInt(*e.WebSearchPer1k))
			q, r := new(big.Int).QuoRem(n, big.NewInt(1000), new(big.Int))
			if r.Sign() > 0 {
				q.Add(q, big.NewInt(1))
			}
			total.Add(total, new(big.Rat).SetInt(q))
		}
	}
	v, err := model.RoundRat(total)
	if err != nil {
		return 0, model.PricePartial
	}
	return v, status
}
