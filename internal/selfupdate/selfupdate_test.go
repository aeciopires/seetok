// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package selfupdate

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

	"github.com/aeciopires/seetok/internal/netclient"
)

// fakeScript is a stand-in seetok binary: `-v` prints its version.
func fakeScript(v string) []byte { return []byte("#!/bin/sh\necho \"seetok " + v + "\"\n") }

// archive builds seetok-<v>-<os>-<arch>.tar.gz holding bin.
func archive(t *testing.T, v, goos, goarch string, bin []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	dir := "seetok-" + v + "-" + goos + "-" + goarch + "/"
	for _, f := range []struct {
		name string
		data []byte
	}{{dir + "LICENSE", []byte("GPL")}, {dir + "seetok", bin}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(f.data)
	}
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

func sumLine(data []byte, name string) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:]) + "  " + name + "\n"
}

// fakeGitHub answers like GitHub: github.com redirects to the asset host.
type fakeGitHub struct {
	files map[string][]byte // path on the asset host -> body
	hosts []string
}

func (f *fakeGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	f.hosts = append(f.hosts, r.URL.Hostname())
	if r.URL.Hostname() == "github.com" {
		p := strings.TrimPrefix(r.URL.Path, "/"+Repo+"/releases")
		h := http.Header{}
		h.Set("Location", "https://release-assets.githubusercontent.com/assets"+p)
		return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}
	if b, ok := f.files[strings.TrimPrefix(r.URL.Path, "/assets")]; ok {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
	}
	return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

// release publishes version v for linux/amd64 (and a darwin entry).
func release(t *testing.T, v string, bin []byte) *fakeGitHub {
	t.Helper()
	a := archive(t, v, "linux", "amd64", bin)
	sums := sumLine(a, AssetName(v, "linux", "amd64")) + sumLine([]byte("x"), AssetName(v, "darwin", "arm64")) + "garbage line\n"
	return &fakeGitHub{files: map[string][]byte{
		"/latest/download/SHA256SUMS":                           []byte(sums),
		"/download/" + v + "/" + AssetName(v, "linux", "amd64"): a,
	}}
}

func client(rt http.RoundTripper) *netclient.Client {
	netclient.AllowGET(Hosts...)
	return netclient.New(netclient.Options{Transport: rt})
}

func TestLatestAndDownload(t *testing.T) {
	gh := release(t, "1.2.3", fakeScript("1.2.3"))
	c := client(gh)
	r, err := Latest(t.Context(), c)
	if err != nil || r.Version != "1.2.3" || len(r.Sums) != 2 {
		t.Fatalf("latest: %+v %v", r, err)
	}
	if r.NotesURL() != "https://github.com/aeciopires/seetok/releases/tag/1.2.3" {
		t.Error(r.NotesURL())
	}
	bin, err := Download(t.Context(), c, r, "linux", "amd64")
	if err != nil || !bytes.Equal(bin, fakeScript("1.2.3")) {
		t.Fatalf("download: %v", err)
	}
	if strings.Join(gh.hosts, ",") != "github.com,release-assets.githubusercontent.com,github.com,release-assets.githubusercontent.com" {
		t.Errorf("hosts %v", gh.hosts)
	}
	if _, err := Download(t.Context(), c, r, "linux", "arm64"); !errors.Is(err, ErrNoAsset) {
		t.Errorf("missing platform: %v", err)
	}
	// A tampered archive is refused.
	gh.files["/download/1.2.3/"+AssetName("1.2.3", "linux", "amd64")] = archive(t, "1.2.3", "linux", "amd64", []byte("evil"))
	if _, err := Download(t.Context(), c, r, "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "SHA-256 does not match") {
		t.Errorf("tampered archive: %v", err)
	}
}

func TestLatestRefusesOtherHosts(t *testing.T) {
	old := BaseURL
	BaseURL = "https://evil.example/releases"
	t.Cleanup(func() { BaseURL = old })
	if _, err := Latest(t.Context(), client(release(t, "1.2.3", nil))); !errors.Is(err, netclient.ErrHostNotAllow) {
		t.Errorf("want the allow-list error, got %v", err)
	}
}

func TestParseSums(t *testing.T) {
	if _, err := ParseSums([]byte("nothing here\n")); err == nil {
		t.Error("empty sums accepted")
	}
	two := sumLine([]byte("a"), AssetName("1.0.0", "linux", "amd64")) + sumLine([]byte("b"), AssetName("1.0.1", "linux", "arm64"))
	if _, err := ParseSums([]byte(two)); err == nil {
		t.Error("two versions accepted")
	}
	r, err := ParseSums([]byte(sumLine([]byte("a"), "*"+AssetName("2.0.0", "darwin", "amd64")) + "zz  " + AssetName("2.0.0", "linux", "amd64") + "\n"))
	if err != nil || r.Version != "2.0.0" || len(r.Sums) != 1 {
		t.Errorf("binary-mode name and bad hash: %+v %v", r, err)
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{{"1.0.1", "1.0.0", 1, true}, {"1.0.0", "1.0.0", 0, true}, {"1.9.0", "1.10.0", -1, true}, {"2.0.0", "10.0.0", -1, true},
		{"1.0.0", "dev", 0, false}, {"v1.0.0", "1.0.0", 0, false}} {
		if got, ok := Compare(c.a, c.b); got != c.want || ok != c.ok {
			t.Errorf("Compare(%s, %s) = %d %v", c.a, c.b, got, ok)
		}
	}
}

func TestDetect(t *testing.T) {
	none := func(string) string { return "" }
	if Detect("/usr/local/bin/seetok", true, none) != Container {
		t.Error("container")
	}
	if Detect("/home/u/.local/share/mise/installs/github-aeciopires-seetok/1.0.0/seetok", false, none) != Mise {
		t.Error("mise default dir")
	}
	custom := func(k string) string {
		if k == "MISE_DATA_DIR" {
			return "/opt/m"
		}
		return ""
	}
	if Detect("/opt/m/installs/github-aeciopires-seetok/1.0.0/seetok", false, custom) != Mise {
		t.Error("MISE_DATA_DIR")
	}
	if Detect("/home/u/.local/bin/seetok", false, none) != Binary {
		t.Error("binary")
	}
	if strings.Join(MiseCommand("1.2.3"), " ") != "mise use -g github:aeciopires/seetok@1.2.3" {
		t.Error(MiseCommand("1.2.3"))
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "seetok")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A binary that reports another version is refused; the old file stays.
	if err := Replace(t.Context(), exe, fakeScript("9.9.8"), "9.9.9"); err == nil {
		t.Fatal("wrong version accepted")
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("old binary changed after a refused update")
	}
	if err := Replace(t.Context(), exe, fakeScript("9.9.9"), "9.9.9"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); !bytes.Equal(b, fakeScript("9.9.9")) {
		t.Fatal("not replaced")
	}
	if st, _ := os.Stat(exe); st.Mode().Perm()&0o100 == 0 {
		t.Error("not executable")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".seetok-update-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestExtractRejects(t *testing.T) {
	if _, err := extract([]byte("not gzip"), "x"); err == nil {
		t.Error("not gzip")
	}
	a := archive(t, "1.0.0", "linux", "amd64", []byte("bin"))
	if _, err := extract(a, "other/seetok"); err == nil {
		t.Error("missing entry")
	}
}
