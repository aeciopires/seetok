// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package selfupdate implements `seetok update`: find the latest GitHub
// release, check the release's keyless Sigstore signature of SHA256SUMS
// (offline, against the trusted root built into seetok), download the archive
// for this platform, check it against SHA256SUMS and replace the running
// binary. It runs only on
// demand; nothing here is called by the dashboard or the collectors.
package selfupdate

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/aeciopires/seetok/internal/netclient"
)

// Repo is the GitHub repository whose releases are used.
const Repo = "aeciopires/seetok"

// BaseURL is the releases URL (a variable for tests).
var BaseURL = "https://github.com/" + Repo + "/releases"

// Hosts are the hosts a release download goes through: github.com answers
// with a redirect to GitHub's release-asset storage. They are allow-listed
// only while `seetok update` runs.
var Hosts = []string{"github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"}

// Size caps.
const (
	MaxSumsBytes    = 64 << 10
	MaxBundleBytes  = 256 << 10
	MaxArchiveBytes = 64 << 20
	MaxBinaryBytes  = 128 << 20
)

// ErrNoAsset is returned when the release has no archive for this platform.
var ErrNoAsset = errors.New("no release archive for this platform")

// BundleName is the release asset with the Sigstore bundle of SHA256SUMS.
const BundleName = "SHA256SUMS.sigstore.json"

// Release is the latest published release.
type Release struct {
	Version string
	Sums    map[string]string // archive name -> lowercase hex SHA-256
	Raw     []byte            // SHA256SUMS as published (what is signed)
}

// NotesURL is the release page.
func (r Release) NotesURL() string { return BaseURL + "/tag/" + r.Version }

var (
	assetRe  = regexp.MustCompile(`^seetok-(\d+\.\d+\.\d+)-(linux|darwin)-(amd64|arm64)\.tar\.gz$`)
	semverRe = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)
)

// Latest reads SHA256SUMS of the latest release (one request, followed
// through GitHub's redirect) and takes the version from its archive names.
func Latest(ctx context.Context, c *netclient.Client) (Release, error) {
	data, err := c.Get(ctx, BaseURL+"/latest/download/SHA256SUMS", MaxSumsBytes)
	if err != nil {
		return Release{}, fmt.Errorf("latest release: %w", err)
	}
	return ParseSums(data)
}

// ParseSums parses a SHA256SUMS file ("<hex>  <name>" per line).
func ParseSums(data []byte) (Release, error) {
	r := Release{Sums: map[string]string{}, Raw: data}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		sum, name := strings.ToLower(f[0]), strings.TrimPrefix(f[1], "*")
		if _, err := hex.DecodeString(sum); err != nil || len(sum) != 64 {
			continue
		}
		m := assetRe.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		if r.Version != "" && r.Version != m[1] {
			return Release{}, fmt.Errorf("SHA256SUMS lists two versions (%s, %s)", r.Version, m[1])
		}
		r.Version = m[1]
		r.Sums[name] = sum
	}
	if r.Version == "" {
		return Release{}, errors.New("SHA256SUMS lists no seetok archive")
	}
	return r, nil
}

// LoadTrustedRoot returns the Sigstore trusted root (a variable for tests).
var LoadTrustedRoot = EmbeddedTrustedRoot

// Verify downloads the release's Sigstore bundle and checks, offline, that
// SHA256SUMS was signed by this repository's release workflow for the tag
// r.Version. Every error wraps ErrSignature.
func Verify(ctx context.Context, c *netclient.Client, r Release) error {
	tr, err := LoadTrustedRoot()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSignature, err)
	}
	bundle, err := c.Get(ctx, BaseURL+"/download/"+r.Version+"/"+BundleName, MaxBundleBytes)
	if err != nil {
		return fmt.Errorf("%w: download %s: %w", ErrSignature, BundleName, err)
	}
	return tr.VerifyBundle(r.Raw, bundle, ReleaseIdentity(r.Version))
}

// Compare compares two x.y.z versions numerically. ok is false when one of
// them is not x.y.z (a development build).
func Compare(a, b string) (cmp int, ok bool) {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return 0, false
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	m := semverRe.FindStringSubmatch(v)
	if m == nil {
		return out, false
	}
	for i := range 3 {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// AssetName is the archive name of a version for a platform.
func AssetName(version, goos, goarch string) string {
	return "seetok-" + version + "-" + goos + "-" + goarch + ".tar.gz"
}

// Download fetches the archive for goos/goarch, checks it against the
// release's SHA-256 and returns the seetok binary inside it.
func Download(ctx context.Context, c *netclient.Client, r Release, goos, goarch string) ([]byte, error) {
	name := AssetName(r.Version, goos, goarch)
	want, ok := r.Sums[name]
	if !ok {
		return nil, fmt.Errorf("%w (%s/%s)", ErrNoAsset, goos, goarch)
	}
	data, err := c.Get(ctx, BaseURL+"/download/"+r.Version+"/"+name, MaxArchiveBytes)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != want {
		return nil, fmt.Errorf("%s: SHA-256 does not match SHA256SUMS: download refused", name)
	}
	return extract(data, strings.TrimSuffix(name, ".tar.gz")+"/seetok")
}

// extract returns the regular file at path in a tar.gz archive.
func extract(archive []byte, path string) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("archive: %w", err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("archive has no %s", path)
		}
		if err != nil {
			return nil, fmt.Errorf("archive: %w", err)
		}
		if h.Name != path && h.Name != "./"+path {
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > MaxBinaryBytes {
			return nil, fmt.Errorf("archive: %s is not a regular file of a sane size", path)
		}
		return io.ReadAll(io.LimitReader(tr, MaxBinaryBytes))
	}
}

// Method is how this seetok was installed, which decides how it is updated.
type Method int

const (
	// Binary is a release archive, `make install` or `go install`; seetok
	// replaces its own file.
	Binary Method = iota
	// Mise is an install by mise (`github:aeciopires/seetok`); mise updates it.
	Mise
	// Container is the Docker image; the image is updated, not the binary.
	Container
)

// Detect tells the install method from the executable path.
func Detect(exe string, inContainer bool, env func(string) string) Method {
	if inContainer {
		return Container
	}
	p := filepath.ToSlash(exe)
	if d := env("MISE_DATA_DIR"); d != "" && strings.HasPrefix(p, filepath.ToSlash(filepath.Join(d, "installs"))+"/") {
		return Mise
	}
	if strings.Contains(p, "/mise/installs/") {
		return Mise
	}
	return Binary
}

// MiseCommand is the mise command that installs version v globally.
func MiseCommand(v string) []string {
	return []string{"mise", "use", "-g", "github:" + Repo + "@" + v}
}

// Replace writes bin next to exe, checks that it runs and reports version
// want, then renames it over exe (atomic on the same file system).
func Replace(ctx context.Context, exe string, bin []byte, want string) error {
	dir := filepath.Dir(exe)
	mode := os.FileMode(0o755)
	if st, err := os.Stat(exe); err == nil {
		mode = st.Mode().Perm() | 0o100
	}
	tmp, err := os.CreateTemp(dir, ".seetok-update-*")
	if err != nil {
		return fmt.Errorf("cannot write in %s (%w): run `seetok update` as the owner of the file, or reinstall", dir, err)
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after the rename
	if _, err := tmp.Write(bin); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, name, "-v").Output()
	if err != nil || strings.TrimSpace(string(out)) != "seetok "+want {
		return fmt.Errorf("the downloaded binary does not run or does not report seetok %s: update stopped, nothing replaced", want)
	}
	if err := os.Rename(name, exe); err != nil {
		return fmt.Errorf("replace %s: %w", exe, err)
	}
	return nil
}
