// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/aeciopires/seetok/internal/selfupdate"
	"github.com/aeciopires/seetok/internal/testutil/sigstoretest"
	"github.com/aeciopires/seetok/internal/version"
)

// fakeRelease serves release v for linux/amd64 like GitHub (redirect to the
// asset host); the binary is a script that answers `-v`. SHA256SUMS is
// signed by a fake Sigstore that newFakeRelease installs as trusted root.
type fakeRelease struct{ files map[string][]byte }

func newFakeRelease(t *testing.T, v string) *fakeRelease {
	t.Helper()
	bin := []byte("#!/bin/sh\necho \"seetok " + v + "\"\n")
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	name := selfupdate.AssetName(v, "linux", "amd64")
	_ = tw.WriteHeader(&tar.Header{Name: strings.TrimSuffix(name, ".tar.gz") + "/seetok", Mode: 0o755, Size: int64(len(bin)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(bin)
	_ = tw.Close()
	_ = zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	sig := sigstoretest.New(t)
	old := selfupdate.LoadTrustedRoot
	selfupdate.LoadTrustedRoot = func() (*selfupdate.TrustedRoot, error) { return selfupdate.ParseTrustedRoot(sig.TrustedRoot()) }
	t.Cleanup(func() { selfupdate.LoadTrustedRoot = old })
	return &fakeRelease{files: map[string][]byte{
		"/latest/download/SHA256SUMS": sums,
		"/download/" + v + "/" + name: buf.Bytes(),
		"/download/" + v + "/" + selfupdate.BundleName: sig.Bundle(sums, sigstoretest.Options{
			SAN: selfupdate.ReleaseIdentity(v).SAN,
		}),
	}}
}

func (f *fakeRelease) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == "github.com" {
		h := http.Header{}
		h.Set("Location", "https://release-assets.githubusercontent.com/a"+strings.TrimPrefix(r.URL.Path, "/aeciopires/seetok/releases"))
		return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}
	if b, ok := f.files[strings.TrimPrefix(r.URL.Path, "/a")]; ok {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
	}
	return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

// updateEnv installs the fakes: running version cur, latest release latest,
// and an installed binary at exe.
func updateEnv(t *testing.T, cur, latest, exe string) env {
	t.Helper()
	e := setup(t)
	oldT, oldV, oldExe, oldP := transport, version.Version, updateExe, updatePlatform
	transport, version.Version = newFakeRelease(t, latest), cur
	updateExe = func() (string, error) { return exe, nil }
	updatePlatform = func() (string, string) { return "linux", "amd64" }
	t.Cleanup(func() { transport, version.Version, updateExe, updatePlatform = oldT, oldV, oldExe, oldP })
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	// setup's args hold --offline; update needs the network.
	args := e.args[:0:0]
	for _, a := range e.args {
		if a != "--offline" {
			args = append(args, a)
		}
	}
	e.args = args
	return e
}

func runIn(t *testing.T, in string, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(in))
	root.SetArgs(args)
	err := root.ExecuteContext(t.Context())
	return out.String(), err
}

func TestUpdateBinary(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "bin", "seetok")
	e := updateEnv(t, "1.0.0", "1.0.1", exe)
	upd := append([]string{"update"}, e.args...)
	// Declined: nothing changes.
	out, err := runIn(t, "n\n", upd...)
	if err != nil || !strings.Contains(out, "Signature verified") || !strings.Contains(out, "1.0.0 → 1.0.1") || !strings.Contains(out, "Replace "+exe) || !strings.Contains(out, "Update canceled") {
		t.Fatalf("declined: %v %q", err, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("binary changed without confirmation")
	}
	// --check never asks or changes anything.
	if out, err := runIn(t, "", append(upd, "--check")...); err != nil || strings.Contains(out, "[y/N]") {
		t.Fatalf("check: %v %q", err, out)
	}
	// Confirmed.
	out, err = runIn(t, "y\n", upd...)
	if err != nil || !strings.Contains(out, "SHA-256 matches") || !strings.Contains(out, "seetok updated to 1.0.1") {
		t.Fatalf("update: %v %q", err, out)
	}
	if b, _ := os.ReadFile(exe); !strings.Contains(string(b), "seetok 1.0.1") {
		t.Fatal("binary not replaced")
	}
}

func TestUpdateUpToDateAndDev(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "seetok")
	e := updateEnv(t, "1.0.1", "1.0.1", exe)
	if out, err := runIn(t, "", append([]string{"update"}, e.args...)...); err != nil || !strings.Contains(out, "seetok 1.0.1 is the latest version") {
		t.Fatalf("up to date: %v %q", err, out)
	}
	version.Version = "dev"
	if out, err := runIn(t, "", append([]string{"update"}, e.args...)...); err != nil || !strings.Contains(out, "development build") {
		t.Fatalf("dev: %v %q", err, out)
	}
	if _, err := runIn(t, "", append([]string{"update", "--offline"}, e.args...)...); err == nil || !strings.Contains(err.Error(), "needs the network") {
		t.Errorf("offline: %v", err)
	}
}

func TestUpdateMiseAndContainer(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "mise", "installs", "github-aeciopires-seetok", "1.0.0", "seetok")
	e := updateEnv(t, "1.0.0", "1.0.1", exe)
	var ran []string
	old := runExternal
	runExternal = func(_ *cobra.Command, argv []string) error { ran = argv; return nil }
	t.Cleanup(func() { runExternal = old })
	out, err := runIn(t, "", append([]string{"update", "--yes"}, e.args...)...)
	if err != nil || strings.Join(ran, " ") != "mise use -g github:aeciopires/seetok@1.0.1" || !strings.Contains(out, "seetok updated to 1.0.1") {
		t.Fatalf("mise: %v %v %q", err, ran, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Error("a mise install must be updated by mise, not replaced")
	}
	inContainer = func() bool { return true }
	t.Cleanup(func() { inContainer = func() bool { return false } })
	ran = nil
	out, err = runIn(t, "", append([]string{"update", "--yes"}, e.args...)...)
	if err != nil || !strings.Contains(out, "docker pull aeciopires/seetok:1.0.1") || ran != nil {
		t.Fatalf("container: %v %q", err, out)
	}
}

// TestUpdateRefusesBadSignature: a SHA256SUMS that does not match its
// Sigstore bundle (or no bundle) stops the update before any question.
func TestUpdateRefusesBadSignature(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "seetok")
	e := updateEnv(t, "1.0.0", "1.0.1", exe)
	fr, ok := transport.(*fakeRelease)
	if !ok {
		t.Fatal("transport is not the fake release")
	}
	upd := append([]string{"update", "--yes"}, e.args...)
	fr.files["/latest/download/SHA256SUMS"] = append(fr.files["/latest/download/SHA256SUMS"], "# tampered\n"...)
	out, err := runIn(t, "", upd...)
	if !errors.Is(err, selfupdate.ErrSignature) || strings.Contains(out, "[y/N]") || strings.Contains(out, "A new version") {
		t.Fatalf("tampered: %v %q", err, out)
	}
	delete(fr.files, "/download/1.0.1/"+selfupdate.BundleName)
	if _, err := runIn(t, "", upd...); !errors.Is(err, selfupdate.ErrSignature) {
		t.Fatalf("no bundle: %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("binary changed despite a bad signature")
	}
}
