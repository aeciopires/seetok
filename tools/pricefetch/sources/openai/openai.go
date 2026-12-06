// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Package openai is the price fetcher brick for OpenAI's official pricing page
// (Markdown form). Only the "Standard" tables are used.
package openai

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/tools/pricefetch/fetch"
)

// URL is the official pricing page (Markdown).
const URL = "https://developers.openai.com/api/docs/pricing.md"

// Fetcher parses the OpenAI pricing page.
type Fetcher struct{}

func init() { fetch.RegisterFetcher(Fetcher{}) }

// Provider implements pricing.Fetcher.
func (Fetcher) Provider() string { return "openai" }

// URLs implements pricing.Fetcher.
func (Fetcher) URLs() []string { return []string{URL} }

var (
	ctxSuffixRe = regexp.MustCompile(`\s*\(<\s*([0-9]+)K context length\)\s*$`)
	thresholdRe = regexp.MustCompile(`Short context: ≤([0-9]+)K input tokens`)
)

// Parse implements pricing.Fetcher.
func (Fetcher) Parse(pages map[string][]byte, retrieved time.Time) ([]pricing.Entry, error) {
	doc := string(pages[URL])
	sec, ok := fetch.Section(doc, "### Standard pricing data")
	if !ok {
		return nil, errors.New("openai: section 'Standard pricing data' not found")
	}
	threshold := int64(0)
	if m := thresholdRe.FindStringSubmatch(doc); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		threshold = n * 1000
	}
	var out []pricing.Entry
	seen := map[string]bool{}
	for _, t := range fetch.Tables(sec) {
		h := make([]string, len(t.Header))
		for i, c := range t.Header {
			h[i] = strings.ToLower(c)
		}
		switch {
		case len(h) == 11 && strings.Contains(h[1], "short context input") && strings.Contains(h[6], "long context input"):
			for _, r := range t.Rows {
				if len(r) != 11 {
					continue
				}
				name := fetch.CleanCell(r[0])
				th := threshold
				if m := ctxSuffixRe.FindStringSubmatch(name); m != nil {
					n, _ := strconv.ParseInt(m[1], 10, 64)
					th = n * 1000
					name = ctxSuffixRe.ReplaceAllString(name, "")
				}
				e, err := entry(name, r[1], r[2], r[3], r[4], r[5], retrieved)
				if err != nil {
					return nil, err
				}
				if th > 0 && fetch.Money(r[6]) != "" {
					in, _ := model.ParseUSDPerMTok(fetch.Money(r[6]))
					outP, _ := model.ParseUSDPerMTok(fetch.Money(r[7]))
					tier := pricing.Tier{AboveInputTokens: th, Input: in, Output: outP}
					tier.CacheRead, _ = opt(r[8])
					tier.CacheWrite5m, _ = opt(r[9])
					tier.CacheWrite1h, _ = opt(r[10])
					if in > 0 && outP > 0 {
						e.Tiers = []pricing.Tier{tier}
					}
				}
				if !seen[e.Model] {
					seen[e.Model] = true
					out = append(out, e)
				}
			}
		case len(h) == 4 && h[1] == "input" && h[2] == "output" && strings.Contains(h[3], "cached"):
			for _, r := range t.Rows {
				if len(r) != 4 {
					continue
				}
				e, err := entry(fetch.CleanCell(r[0]), r[1], r[2], r[3], "", "", retrieved)
				if err != nil {
					return nil, err
				}
				if !seen[e.Model] {
					seen[e.Model] = true
					out = append(out, e)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("openai: no standard price rows recognized")
	}
	return out, nil
}

func opt(cell string) (*int64, error) {
	m := fetch.Money(cell)
	if m == "" {
		return nil, nil
	}
	v, err := model.ParseUSDPerMTok(m)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// entry builds an entry. OpenAI's short-TTL (30 min) and long-TTL (12 h)
// cache writes map to the CacheWrite5m and CacheWrite1h slots.
func entry(name, in, out, cached, wShort, wLong string, retrieved time.Time) (pricing.Entry, error) {
	id := strings.ToLower(strings.TrimSpace(name))
	if id == "" || strings.ContainsAny(id, " |") {
		return pricing.Entry{}, fmt.Errorf("openai: unexpected model cell %q", name)
	}
	e := pricing.Entry{Provider: "openai", Model: id, SourceURL: URL, RetrievedAt: retrieved}
	var err error
	if e.Input, err = model.ParseUSDPerMTok(fetch.Money(in)); err != nil {
		return e, fmt.Errorf("openai %s input: %w", id, err)
	}
	if e.Output, err = model.ParseUSDPerMTok(fetch.Money(out)); err != nil {
		return e, fmt.Errorf("openai %s output: %w", id, err)
	}
	if e.CacheRead, err = opt(cached); err != nil {
		return e, err
	}
	if e.CacheWrite5m, err = opt(wShort); err != nil {
		return e, err
	}
	if e.CacheWrite1h, err = opt(wLong); err != nil {
		return e, err
	}
	return e, nil
}
