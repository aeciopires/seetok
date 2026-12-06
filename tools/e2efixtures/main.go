// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Command e2efixtures prepares test/e2e/.work: a fake home with every fixture
// source (SQL scripts turned into SQLite files) and an empty home. Dev-only.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aeciopires/seetok/internal/testutil"
)

type tb struct{ testing.TB }

func (tb) Helper()                        {}
func (tb) Fatalf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...); os.Exit(1) }
func (tb) Fatal(a ...any)                 { fmt.Fprintln(os.Stderr, a...); os.Exit(1) }

func main() {
	work := "test/e2e/.work"
	if err := os.RemoveAll(work); err != nil {
		panic(err)
	}
	home := filepath.Join(work, "home")
	t := tb{}
	testutil.CopyTree(t, testutil.Testdata("claude", "2.1"), filepath.Join(home, "claude"))
	testutil.CopyTree(t, testutil.Testdata("opencode"), filepath.Join(home, "opencode"))
	testutil.CopyTree(t, testutil.Testdata("cursor"), filepath.Join(home, "cursor"))
	for _, d := range []string{filepath.Join(work, "empty-home"), filepath.Join(work, "data")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			panic(err)
		}
	}
	fmt.Println("e2e fixtures ready in", work)
}
