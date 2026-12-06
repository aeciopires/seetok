// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build !no_claude

// Package all imports every collector brick: one file and one blank import
// per brick, each behind a no_<id> build tag (plan 5.5).
package all

import _ "github.com/aeciopires/seetok/internal/collectors/claude" // Claude Code brick
