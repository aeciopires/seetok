// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package opencode

import "os"

func writeFile(p, body string) error { return os.WriteFile(p, []byte(body), 0o644) }
