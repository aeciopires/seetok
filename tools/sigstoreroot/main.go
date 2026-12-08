// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Command sigstoreroot refreshes internal/selfupdate/trusted_root.json, the
// Sigstore public trusted root (Fulcio CA certificates and Rekor keys) that
// `seetok update` embeds to verify release signatures offline. It downloads
// the file from Sigstore's root-signing repository, checks that seetok can
// parse it and that it still verifies the 1.0.0 release bundle, then writes
// it. Used by `make sigstore-root`; review the diff before committing.
package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/aeciopires/seetok/internal/selfupdate"
)

const (
	url  = "https://raw.githubusercontent.com/sigstore/root-signing/main/targets/trusted_root.json"
	dest = "internal/selfupdate/trusted_root.json"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sigstoreroot:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	tr, err := selfupdate.ParseTrustedRoot(data)
	if err != nil {
		return err
	}
	td := filepath.Join("internal", "selfupdate", "testdata")
	sums, err := os.ReadFile(filepath.Join(td, "SHA256SUMS-1.0.0"))
	if err != nil {
		return err
	}
	bundle, err := os.ReadFile(filepath.Join(td, "SHA256SUMS-1.0.0.sigstore.json"))
	if err != nil {
		return err
	}
	if err := tr.VerifyBundle(sums, bundle, selfupdate.ReleaseIdentity("1.0.0")); err != nil {
		return fmt.Errorf("the new root does not verify the 1.0.0 release: %w", err)
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil { //nolint:gosec // G306: public data, committed to the repository
		return err
	}
	fmt.Println("wrote", dest, "- review `git diff` before committing")
	return nil
}
