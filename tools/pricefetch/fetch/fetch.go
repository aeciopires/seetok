// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Package fetch is the registry of the dev-only price fetcher bricks (plan
// 7.7, D3): only the project reads the official pricing pages, in CI and with
// `make prices-fetch`. Nothing here is linked into the release binary.
package fetch

import (
	"cmp"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/pricing"
)

// Fetcher is a price fetcher brick: one provider's official pricing page(s).
type Fetcher interface {
	Provider() string
	URLs() []string
	// Parse turns the fetched pages (by URL) into entries. It must fail rather
	// than return a guess when the page structure is not recognized.
	Parse(pages map[string][]byte, retrievedAt time.Time) ([]pricing.Entry, error)
}

var (
	mu       sync.Mutex
	fetchers []Fetcher
)

// MaxPageBytes caps one page.
const MaxPageBytes = 8 << 20

// RegisterFetcher registers a fetcher brick and allow-lists its hosts for the
// dev tool's own netclient.
func RegisterFetcher(f Fetcher) {
	mu.Lock()
	defer mu.Unlock()
	for _, u := range f.URLs() {
		if pu, err := url.Parse(u); err == nil {
			netclient.AllowGET(pu.Hostname())
		}
	}
	fetchers = append(fetchers, f)
	slices.SortFunc(fetchers, func(a, b Fetcher) int { return cmp.Compare(a.Provider(), b.Provider()) })
}

// Fetchers returns the registered fetchers.
func Fetchers() []Fetcher {
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(fetchers)
}
