// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Command seetok shows the tokens and estimated cost of AI coding tools,
// reading their local usage data read-only.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/aeciopires/seetok/internal/cli"
)

func main() {
	if err := cli.NewRoot().ExecuteContext(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "seetok:", err)
		os.Exit(1)
	}
}
