// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package pipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/model"
)

type panicky struct{}

func (panicky) Descriptor() collectors.Descriptor { return collectors.Descriptor{ID: "p"} }
func (panicky) Discover(context.Context, collectors.SourceConfig) ([]model.Source, error) {
	return nil, nil
}
func (panicky) Collect(context.Context, model.Source, collectors.Checkpoints, collectors.Sink) (model.SourceStats, error) {
	panic("boom SEETOK_CANARY_1")
}
func (panicky) Installed(context.Context, collectors.SourceConfig) collectors.InstallInfo {
	return collectors.InstallInfo{}
}

func TestSafeCollectRecovers(t *testing.T) {
	st, err := safeCollect(context.Background(), panicky{}, model.Source{}, nil, &sink{})
	if err == nil || st.Skipped[collectors.SkipPanicRecovered] != 1 {
		t.Fatal(st, err)
	}
}

func TestErrClass(t *testing.T) {
	if errClass(nil) != "" || errClass(context.Canceled) != "canceled" || errClass(catalog.ErrLocked) != "locked" {
		t.Error("classes")
	}
	if c := errClass(errors.New("open /home/u/secret: denied")); c != "*errors.errorString:open" && c != "<nil>:open" {
		t.Logf("class %q", c)
	}
	if got := firstWords(`bad "x" in /home`); got != "bad" {
		t.Errorf("%q", got)
	}
}
