// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Package all imports every price fetcher brick (one line each).
package all

import (
	_ "github.com/aeciopires/seetok/tools/pricefetch/sources/anthropic" // Anthropic official pricing page
	_ "github.com/aeciopires/seetok/tools/pricefetch/sources/google"    // Gemini official pricing page
	_ "github.com/aeciopires/seetok/tools/pricefetch/sources/openai"    // OpenAI official pricing page
)
