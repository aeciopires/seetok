// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Package anthropic is the price fetcher brick for Anthropic's official
// pricing page (Markdown form).
package anthropic

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/tools/pricefetch/fetch"
)

// URL is the official pricing page (Markdown).
const URL = "https://platform.claude.com/docs/en/about-claude/pricing.md"

// Fetcher parses the Anthropic pricing page.
type Fetcher struct{}

func init() { fetch.RegisterFetcher(Fetcher{}) }

// Provider implements pricing.Fetcher.
func (Fetcher) Provider() string { return "anthropic" }

// URLs implements pricing.Fetcher.
func (Fetcher) URLs() []string { return []string{URL} }

var (
	tierRe      = regexp.MustCompile(`(?i)\(for prompts (up to|over) ([0-9,]+) tokens\)`)
	parenRe     = regexp.MustCompile(`\s*\(.*\)\s*$`)
	geoRe       = regexp.MustCompile(`For Claude ([0-9.]+) and later models, specifying US-only inference through the ` + "`inference_geo`" + ` parameter incurs a ([0-9.]+)x multiplier`)
	webSearchRe = regexp.MustCompile(`web search costs \*\*\$([0-9.]+) USD per 1,000 searches\*\*`)
	versionRe   = regexp.MustCompile(`-(\d+)(?:-(\d+))?$`)
)

// ModelID converts a display name ("Claude Opus 4.1") to an API id
// ("claude-opus-4-1").
func ModelID(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.NewReplacer(" ", "-", ".", "-").Replace(name)
	return name
}

// Parse implements pricing.Fetcher.
func (Fetcher) Parse(pages map[string][]byte, retrieved time.Time) ([]pricing.Entry, error) {
	doc := string(pages[URL])
	sec, ok := fetch.Section(doc, "## Model pricing")
	if !ok {
		return nil, errors.New("anthropic: section 'Model pricing' not found")
	}
	tables := fetch.Tables(sec)
	if len(tables) == 0 {
		return nil, errors.New("anthropic: model pricing table not found")
	}
	t := tables[0]
	want := []string{"model", "base input", "5m cache", "1h cache", "cache hits", "output"}
	if len(t.Header) != len(want) {
		return nil, fmt.Errorf("anthropic: unexpected table header %q", t.Header)
	}
	for i, w := range want {
		if !strings.Contains(strings.ToLower(t.Header[i]), w) {
			return nil, fmt.Errorf("anthropic: unexpected column %q", t.Header[i])
		}
	}
	type row struct {
		prices [5]int64 // in, cw5, cw1h, cr, out
	}
	base := map[string]*pricing.Entry{}
	var order []string
	for _, r := range t.Rows {
		if len(r) != 6 {
			continue
		}
		name := fetch.CleanCell(r[0])
		tierAbove := int64(-1)
		if m := tierRe.FindStringSubmatch(name); m != nil {
			n, _ := strconv.ParseInt(strings.ReplaceAll(m[2], ",", ""), 10, 64)
			if strings.EqualFold(m[1], "over") {
				tierAbove = n
			}
		}
		name = parenRe.ReplaceAllString(name, "")
		if !strings.HasPrefix(strings.ToLower(name), "claude ") {
			continue
		}
		var p row
		for i, col := range []int{1, 2, 3, 4, 5} {
			v, err := model.ParseUSDPerMTok(fetch.Money(r[col]))
			if err != nil {
				return nil, fmt.Errorf("anthropic: %s column %d: %w", name, col, err)
			}
			p.prices[i] = v
		}
		id := ModelID(name)
		if tierAbove >= 0 {
			e, ok := base[id]
			if !ok {
				return nil, fmt.Errorf("anthropic: tier row before base row for %s", id)
			}
			e.Tiers = append(e.Tiers, pricing.Tier{
				AboveInputTokens: tierAbove, Input: p.prices[0], Output: p.prices[4],
				CacheRead: new(p.prices[3]), CacheWrite5m: new(p.prices[1]), CacheWrite1h: new(p.prices[2]),
			})
			continue
		}
		if _, dup := base[id]; dup {
			continue
		}
		e := &pricing.Entry{
			Provider: "anthropic", Model: id, Aliases: aliases(id),
			Input: p.prices[0], Output: p.prices[4],
			CacheRead: new(p.prices[3]), CacheWrite5m: new(p.prices[1]), CacheWrite1h: new(p.prices[2]),
			SourceURL: URL, RetrievedAt: retrieved, Modifiers: map[string]map[string]string{},
		}
		base[id] = e
		order = append(order, id)
	}
	if len(order) == 0 {
		return nil, errors.New("anthropic: no model rows recognized")
	}

	// Fast mode (speed=fast): multiplier = fast input / base input, only when
	// the output ratio is the same.
	if fsec, ok := fetch.Section(doc, "### Fast mode pricing"); ok {
		for _, ft := range fetch.Tables(fsec) {
			if len(ft.Header) < 3 || !strings.Contains(strings.ToLower(ft.Header[1]), "input") {
				continue
			}
			for _, r := range ft.Rows {
				id := ModelID(parenRe.ReplaceAllString(fetch.CleanCell(r[0]), ""))
				e, ok := base[id]
				if !ok {
					continue
				}
				fin, err1 := model.ParseUSDPerMTok(fetch.Money(r[1]))
				fout, err2 := model.ParseUSDPerMTok(fetch.Money(r[2]))
				if err1 != nil || err2 != nil || e.Input == 0 || e.Output == 0 {
					continue
				}
				ri, ro := big.NewRat(fin, e.Input), big.NewRat(fout, e.Output)
				if ri.Cmp(ro) == 0 {
					e.Modifiers["speed"] = map[string]string{"fast": ratString(ri)}
				}
			}
			break
		}
	}

	// Data residency: US-only inference multiplier for models >= the version
	// stated on the page.
	if m := geoRe.FindStringSubmatch(doc); m != nil {
		minVer, err := parseVersion(m[1])
		if err == nil {
			for _, id := range order {
				if v, ok := idVersion(id); ok && v >= minVer {
					base[id].Modifiers["inference_geo"] = map[string]string{"us": m[2]}
				}
			}
		}
	}
	if m := webSearchRe.FindStringSubmatch(doc); m != nil {
		v, err := model.ParseUSD(m[1])
		if err == nil {
			for _, id := range order {
				base[id].WebSearchPer1k = new(v)
			}
		}
	}
	out := make([]pricing.Entry, 0, len(order))
	for _, id := range order {
		e := base[id]
		if len(e.Modifiers) == 0 {
			e.Modifiers = nil
		}
		out = append(out, *e)
	}
	return out, nil
}

// aliases adds the "-0" form for whole versions ("claude-opus-4" ->
// "claude-opus-4-0") and the dotted form used by some gateways.
func aliases(id string) []string {
	var out []string
	m := versionRe.FindStringSubmatch(id)
	if m != nil && m[2] == "" {
		out = append(out, id+"-0")
	}
	if m != nil && m[2] != "" {
		out = append(out, strings.TrimSuffix(id, "-"+m[1]+"-"+m[2])+"-"+m[1]+"."+m[2])
	}
	return out
}

// parseVersion turns "4.6" into 406.
func parseVersion(s string) (int, error) {
	maj, minor, _ := strings.Cut(s, ".")
	a, err := strconv.Atoi(maj)
	if err != nil {
		return 0, err
	}
	b := 0
	if minor != "" {
		if b, err = strconv.Atoi(minor); err != nil {
			return 0, err
		}
	}
	return a*100 + b, nil
}

func idVersion(id string) (int, bool) {
	m := versionRe.FindStringSubmatch(id)
	if m == nil {
		return 0, false
	}
	a, _ := strconv.Atoi(m[1])
	b := 0
	if m[2] != "" {
		b, _ = strconv.Atoi(m[2])
	}
	return a*100 + b, true
}

func ratString(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	return strings.TrimRight(strings.TrimRight(r.FloatString(6), "0"), ".")
}
