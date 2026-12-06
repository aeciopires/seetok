// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package catalog

import "syscall"

func syscallLockEx() int { return syscall.LOCK_EX }
