// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package registry holds the collector bricks compiled into this build.
// Bricks register themselves in init(); internal/collectors/all imports them.
package registry

import (
	"cmp"
	"fmt"
	"slices"
	"sync"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/config"
)

// Palette is the categorical palette assigned to tools in registration order
// (relative luminance 0.12-0.30: at least 3:1 against both theme surfaces,
// plan 7.12; same values as --seetok-cat-* in web/css/10-tokens.css).
var Palette = []string{"#3d6ef5", "#d9661f", "#1f9d57", "#c2479f", "#a68a00", "#0e8fa8", "#8a5cf5", "#d93d3d"}

var (
	mu     sync.RWMutex
	bricks []collectors.Collector
)

// Register adds a brick. It panics on a duplicate id (a programming error).
func Register(c collectors.Collector) {
	mu.Lock()
	defer mu.Unlock()
	id := c.Descriptor().ID
	for _, b := range bricks {
		if b.Descriptor().ID == id {
			panic(fmt.Sprintf("collector %q registered twice", id))
		}
	}
	bricks = append(bricks, c)
	slices.SortStableFunc(bricks, func(a, b collectors.Collector) int {
		da, db := a.Descriptor(), b.Descriptor()
		return cmp.Or(cmp.Compare(da.Order, db.Order), cmp.Compare(da.ID, db.ID))
	})
}

// All returns the registered bricks in display order.
func All() []collectors.Collector {
	mu.RLock()
	defer mu.RUnlock()
	return slices.Clone(bricks)
}

// Get returns a brick by id.
func Get(id string) (collectors.Collector, bool) {
	for _, b := range All() {
		if b.Descriptor().ID == id {
			return b, true
		}
	}
	return nil, false
}

// IDs returns the registered ids.
func IDs() []string {
	var out []string
	for _, b := range All() {
		out = append(out, b.Descriptor().ID)
	}
	return out
}

// Refs returns id/short pairs for config.
func Refs() []config.ToolRef {
	var out []config.ToolRef
	for _, b := range All() {
		d := b.Descriptor()
		out = append(out, config.ToolRef{ID: d.ID, Short: d.Short})
	}
	return out
}

// Color returns the color assigned to a tool (registration order).
func Color(id string) string {
	for i, b := range All() {
		if b.Descriptor().ID == id {
			return Palette[i%len(Palette)]
		}
	}
	return "#8a8f98"
}
