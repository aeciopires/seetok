// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Package google is the price fetcher brick for the Gemini Developer API
// official pricing page (Markdown form). Only paid-tier text prices of the
// "Standard" tab are used.
package google

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/tools/pricefetch/fetch"
)

// URL is the official pricing page (Markdown).
const URL = "https://ai.google.dev/gemini-api/docs/pricing.md.txt"

// Fetcher parses the Gemini pricing page.
type Fetcher struct{}

func init() { fetch.RegisterFetcher(Fetcher{}) }

// Provider implements pricing.Fetcher.
func (Fetcher) Provider() string { return "google" }

// URLs implements pricing.Fetcher.
func (Fetcher) URLs() []string { return []string{URL} }

var (
	headingRe = regexp.MustCompile(`(?m)^## .*\{% id="[^"]*" %\}\s*$`)
	idRe      = regexp.MustCompile("`([a-z0-9][a-z0-9.\\-]*)`")
	priceRe   = regexp.MustCompile(`\$([0-9]+(?:\.[0-9]+)?)(?:,\s*prompts\s*(<=|>)\s*([0-9]+)k)?(?:\s*\(([^)]*)\))?`)
)

type price struct {
	base, above string
	threshold   int64
}

// cellPrice extracts the text price of a paid-tier cell, with an optional
// long-prompt tier. ok is false for "Not available", "Free of charge" or
// non-token prices.
func cellPrice(cell string) (price, bool) {
	var p price
	for line := range strings.SplitSeq(cell, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "per hour") || strings.Contains(line, "storage") {
			continue
		}
		m := priceRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if m[4] != "" && !strings.Contains(strings.ToLower(m[4]), "text") {
			continue // audio/image-only price
		}
		switch m[2] {
		case "", "<=":
			if p.base == "" {
				p.base = m[1]
			}
			if m[3] != "" {
				n, _ := strconv.ParseInt(m[3], 10, 64)
				p.threshold = n * 1000
			}
		case ">":
			p.above = m[1]
			n, _ := strconv.ParseInt(m[3], 10, 64)
			p.threshold = n * 1000
		}
	}
	return p, p.base != ""
}

// Parse implements pricing.Fetcher.
func (Fetcher) Parse(pages map[string][]byte, retrieved time.Time) ([]pricing.Entry, error) {
	doc := string(pages[URL])
	locs := headingRe.FindAllStringIndex(doc, -1)
	var out []pricing.Entry
	seen := map[string]bool{}
	for i, loc := range locs {
		end := len(doc)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		sec := doc[loc[1]:end]
		head, _, ok := strings.Cut(sec, "{% /left-column %}")
		if !ok {
			continue
		}
		ids := idRe.FindAllStringSubmatch(head, -1)
		if len(ids) == 0 {
			continue
		}
		std, ok := standardTab(sec)
		if !ok {
			continue
		}
		rows := rowsOf(std)
		in, okIn := cellPrice(rows["input price"])
		out2, okOut := cellPrice(rows["output price"])
		if !okIn || !okOut {
			continue
		}
		cache, okCache := cellPrice(rows["context caching price"])
		for _, m := range ids {
			id := m[1]
			if seen[id] {
				continue
			}
			e := pricing.Entry{Provider: "google", Model: id, SourceURL: URL, RetrievedAt: retrieved}
			var err error
			if e.Input, err = model.ParseUSDPerMTok(in.base); err != nil {
				return nil, err
			}
			if e.Output, err = model.ParseUSDPerMTok(out2.base); err != nil {
				return nil, err
			}
			if okCache {
				v, err := model.ParseUSDPerMTok(cache.base)
				if err != nil {
					return nil, err
				}
				e.CacheRead = new(v)
			}
			if in.above != "" && out2.above != "" && in.threshold > 0 {
				t := pricing.Tier{AboveInputTokens: in.threshold}
				t.Input, _ = model.ParseUSDPerMTok(in.above)
				t.Output, _ = model.ParseUSDPerMTok(out2.above)
				if okCache && cache.above != "" {
					v, _ := model.ParseUSDPerMTok(cache.above)
					t.CacheRead = new(v)
				} else {
					t.CacheRead = e.CacheRead
				}
				e.Tiers = []pricing.Tier{t}
			}
			seen[id] = true
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("google: no model prices recognized")
	}
	return out, nil
}

// standardTab returns the body of the first {% tab title="Standard" %}.
func standardTab(sec string) (string, bool) {
	_, after, ok := strings.Cut(sec, `{% tab title="Standard" %}`)
	if !ok {
		// Some models have no tabs: use the first table.
		_, after, ok = strings.Cut(sec, "{% table %}")
		if !ok {
			return "", false
		}
		body, _, _ := strings.Cut(after, "{% /table %}")
		return body, true
	}
	body, _, _ := strings.Cut(after, "{% /tab %}")
	return body, true
}

// rowsOf parses a Markdoc table: items separated by "---", each a list of
// "* cell" entries (feature, free tier, paid tier). Returns feature -> paid cell.
func rowsOf(tab string) map[string]string {
	body := tab
	if _, after, ok := strings.Cut(tab, "{% table %}"); ok {
		body, _, _ = strings.Cut(after, "{% /table %}")
	}
	out := map[string]string{}
	for item := range strings.SplitSeq(body, "\n  ---") {
		var cells []string
		for line := range strings.SplitSeq(item, "\n") {
			t := strings.TrimSpace(line)
			if rest, ok := strings.CutPrefix(t, "* "); ok {
				cells = append(cells, rest)
			} else if len(cells) > 0 && t != "" {
				cells[len(cells)-1] += "\n" + t
			}
		}
		if len(cells) < 3 {
			continue
		}
		feature := strings.ToLower(fetch.CleanCell(cells[0]))
		for _, k := range []string{"input price", "output price", "context caching price"} {
			if strings.HasPrefix(feature, k) {
				if _, dup := out[k]; !dup {
					out[k] = cells[2]
				}
			}
		}
	}
	return out
}
