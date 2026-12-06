// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package registry

import (
	"context"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/model"
)

type fake struct {
	id    string
	order int
}

func (f fake) Descriptor() collectors.Descriptor {
	return collectors.Descriptor{ID: f.id, Short: f.id, Order: f.order}
}
func (fake) Discover(context.Context, collectors.SourceConfig) ([]model.Source, error) {
	return nil, nil
}
func (fake) Collect(context.Context, model.Source, collectors.Checkpoints, collectors.Sink) (model.SourceStats, error) {
	return model.SourceStats{}, nil
}
func (fake) Installed(context.Context, collectors.SourceConfig) collectors.InstallInfo {
	return collectors.InstallInfo{}
}

func TestRegistry(t *testing.T) {
	Register(fake{"zz-b", 5})
	Register(fake{"zz-a", 5})
	Register(fake{"zz-first", 1})
	ids := IDs()
	pos := map[string]int{}
	for i, id := range ids {
		pos[id] = i
	}
	if pos["zz-first"] >= pos["zz-a"] || pos["zz-a"] >= pos["zz-b"] {
		t.Fatalf("order %v", ids)
	}
	if _, ok := Get("zz-a"); !ok {
		t.Error("Get")
	}
	if Color("zz-first") != Palette[pos["zz-first"]%len(Palette)] || Color("none") != "#8a8f98" {
		t.Error("Color")
	}
	if len(Refs()) != len(ids) {
		t.Error("Refs")
	}
	defer func() {
		if recover() == nil {
			t.Error("duplicate accepted")
		}
	}()
	Register(fake{"zz-a", 0})
}
