// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package selfupdate

import (
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aeciopires/seetok/internal/testutil/sigstoretest"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestVerifyRealRelease checks the real 1.0.0 release (SHA256SUMS and the
// bundle cosign wrote in the release workflow) against the embedded root.
func TestVerifyRealRelease(t *testing.T) {
	tr, err := EmbeddedTrustedRoot()
	if err != nil {
		t.Fatal(err)
	}
	sums, bundle := readTestdata(t, "SHA256SUMS-1.0.0"), readTestdata(t, "SHA256SUMS-1.0.0.sigstore.json")
	if err := tr.VerifyBundle(sums, bundle, ReleaseIdentity("1.0.0")); err != nil {
		t.Fatalf("real 1.0.0 bundle: %v", err)
	}
	for name, c := range map[string]struct {
		sums []byte
		id   Identity
	}{
		"other tag":      {sums, ReleaseIdentity("1.0.1")},
		"other repo":     {sums, Identity{SAN: strings.Replace(ReleaseIdentity("1.0.0").SAN, "aeciopires/seetok", "someone/seetok", 1), Issuer: Issuer}},
		"other issuer":   {sums, Identity{SAN: ReleaseIdentity("1.0.0").SAN, Issuer: "https://accounts.example"}},
		"tampered sums":  {append(append([]byte{}, sums...), '\n'), ReleaseIdentity("1.0.0")},
		"empty artifact": {nil, ReleaseIdentity("1.0.0")},
	} {
		if err := tr.VerifyBundle(c.sums, bundle, c.id); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// mutate decodes a bundle, lets f change it and encodes it again.
func mutate(t *testing.T, bundle []byte, f func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(bundle, &m); err != nil {
		t.Fatal(err)
	}
	f(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func obj(m map[string]any, path ...string) map[string]any {
	for _, p := range path {
		m = m[p].(map[string]any)
	}
	return m
}

func tlogEntry(m map[string]any) map[string]any {
	return obj(m, "verificationMaterial")["tlogEntries"].([]any)[0].(map[string]any)
}

func TestVerifyBundleRejects(t *testing.T) {
	s := sigstoretest.New(t)
	tr, err := ParseTrustedRoot(s.TrustedRoot())
	if err != nil {
		t.Fatal(err)
	}
	sums := []byte("abc  seetok-1.0.1-linux-amd64.tar.gz\n")
	id := ReleaseIdentity("1.0.1")
	good := s.Bundle(sums, sigstoretest.Options{SAN: id.SAN})
	if err := tr.VerifyBundle(sums, good, id); err != nil {
		t.Fatalf("good bundle: %v", err)
	}
	var other map[string]any
	if err := json.Unmarshal(s.Bundle([]byte("other"), sigstoretest.Options{SAN: id.SAN}), &other); err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	cases := map[string][]byte{
		"not json":         []byte("{"),
		"media type":       mutate(t, good, func(m map[string]any) { m["mediaType"] = "application/json" }),
		"no signature":     mutate(t, good, func(m map[string]any) { delete(m, "messageSignature") }),
		"digest":           mutate(t, good, func(m map[string]any) { obj(m, "messageSignature", "messageDigest")["digest"] = b64([]byte("x")) }),
		"digest algorithm": mutate(t, good, func(m map[string]any) { obj(m, "messageSignature", "messageDigest")["algorithm"] = "SHA2_384" }),
		"signature b64":    mutate(t, good, func(m map[string]any) { obj(m, "messageSignature")["signature"] = "!!" }),
		"other signature": mutate(t, good, func(m map[string]any) {
			obj(m, "messageSignature")["signature"] = obj(other, "messageSignature")["signature"]
		}),
		"no certificate":        mutate(t, good, func(m map[string]any) { delete(obj(m, "verificationMaterial"), "certificate") }),
		"certificate b64":       mutate(t, good, func(m map[string]any) { obj(m, "verificationMaterial", "certificate")["rawBytes"] = "!!" }),
		"certificate der":       mutate(t, good, func(m map[string]any) { obj(m, "verificationMaterial", "certificate")["rawBytes"] = b64([]byte("x")) }),
		"no tlog entry":         mutate(t, good, func(m map[string]any) { obj(m, "verificationMaterial")["tlogEntries"] = []any{} }),
		"tlog kind":             mutate(t, good, func(m map[string]any) { obj(tlogEntry(m), "kindVersion")["version"] = "0.0.2" }),
		"no promise":            mutate(t, good, func(m map[string]any) { delete(tlogEntry(m), "inclusionPromise") }),
		"bad time":              mutate(t, good, func(m map[string]any) { tlogEntry(m)["integratedTime"] = "x" }),
		"unknown log":           mutate(t, good, func(m map[string]any) { obj(tlogEntry(m), "logId")["keyId"] = b64([]byte("unknown")) }),
		"set tampered":          mutate(t, good, func(m map[string]any) { tlogEntry(m)["logIndex"] = "999" }),
		"time moved":            mutate(t, good, func(m map[string]any) { tlogEntry(m)["integratedTime"] = "1" }),
		"body of other":         mutate(t, good, func(m map[string]any) { tlogEntry(m)["canonicalizedBody"] = tlogEntry(other)["canonicalizedBody"] }),
		"wrong SAN":             s.Bundle(sums, sigstoretest.Options{SAN: ReleaseIdentity("1.0.0").SAN}),
		"wrong issuer":          s.Bundle(sums, sigstoretest.Options{SAN: id.SAN, Issuer: "https://accounts.example"}),
		"outside CA times":      s.Bundle(sums, sigstoretest.Options{SAN: id.SAN, Time: time.Now().Add(-48 * time.Hour)}),
		"cert outside log time": s.Bundle(sums, sigstoretest.Options{SAN: id.SAN, CertTime: time.Now().Add(-time.Hour)}),
		"logged other artifact": s.Bundle(sums, sigstoretest.Options{SAN: id.SAN, Log: func(b map[string]any) {
			obj(b, "spec", "data", "hash")["value"] = strings.Repeat("0", 64)
		}}),
		"logged other signature": s.Bundle(sums, sigstoretest.Options{SAN: id.SAN, Log: func(b map[string]any) {
			obj(b, "spec", "signature")["content"] = obj(other, "messageSignature")["signature"]
		}}),
		"logged other certificate": s.Bundle(sums, sigstoretest.Options{SAN: id.SAN, Log: func(b map[string]any) {
			obj(b, "spec", "signature", "publicKey")["content"] = b64([]byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"))
		}}),
		"logged body not json": s.Bundle(sums, sigstoretest.Options{SAN: id.SAN, Log: func(b map[string]any) { b["spec"] = "x" }}),
		"CA not yet valid": func() []byte {
			late := sigstoretest.New(t)
			late.CAStart = time.Now().Add(time.Hour)
			ltr, err := ParseTrustedRoot(late.TrustedRoot())
			if err != nil {
				t.Fatal(err)
			}
			b := late.Bundle(sums, sigstoretest.Options{SAN: id.SAN})
			if err := ltr.VerifyBundle(sums, b, id); err == nil || !strings.Contains(err.Error(), "Fulcio CA") {
				t.Errorf("CA not yet valid: %v", err)
			}
			return b
		}(),
		"other trusted root": func() []byte {
			return sigstoretest.New(t).Bundle(sums, sigstoretest.Options{SAN: id.SAN})
		}(),
	}
	for name, bundle := range cases {
		if err := tr.VerifyBundle(sums, bundle, id); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: want ErrSignature, got %v", name, err)
		}
	}
}

func TestParseTrustedRoot(t *testing.T) {
	for name, in := range map[string]string{
		"not json":   "{",
		"media type": `{"mediaType":"x"}`,
		"empty":      `{"mediaType":"application/vnd.dev.sigstore.trustedroot+json;version=0.1"}`,
		"bad CA":     `{"mediaType":"application/vnd.dev.sigstore.trustedroot+json;version=0.1","certificateAuthorities":[{"certChain":{"certificates":[{"rawBytes":"eA=="}]}}]}`,
		"bad CA b64": `{"mediaType":"application/vnd.dev.sigstore.trustedroot+json;version=0.1","certificateAuthorities":[{"certChain":{"certificates":[{"rawBytes":"!!"}]}}]}`,
	} {
		if _, err := ParseTrustedRoot([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The embedded root has ECDSA Rekor keys and Fulcio CAs.
	tr, err := EmbeddedTrustedRoot()
	if err != nil || len(tr.tlogs) == 0 || len(tr.cas) == 0 {
		t.Fatalf("embedded root: %v", err)
	}
}

func TestVerifyDownloadsBundle(t *testing.T) {
	s := sigstoretest.New(t)
	old := LoadTrustedRoot
	LoadTrustedRoot = func() (*TrustedRoot, error) { return ParseTrustedRoot(s.TrustedRoot()) }
	t.Cleanup(func() { LoadTrustedRoot = old })
	gh := release(t, "1.0.1", fakeScript("1.0.1"))
	c := client(gh)
	r, err := Latest(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	// No bundle published.
	if err := Verify(t.Context(), c, r); !errors.Is(err, ErrSignature) {
		t.Fatalf("missing bundle: %v", err)
	}
	gh.files["/download/1.0.1/"+BundleName] = s.Bundle(r.Raw, sigstoretest.Options{SAN: ReleaseIdentity("1.0.1").SAN})
	if err := Verify(t.Context(), c, r); err != nil {
		t.Fatalf("signed release: %v", err)
	}
	LoadTrustedRoot = func() (*TrustedRoot, error) { return nil, errors.New("broken") }
	if err := Verify(t.Context(), c, r); !errors.Is(err, ErrSignature) {
		t.Fatalf("broken root: %v", err)
	}
}

// Flags of TestReleaseBundle (`make release-verify-signature`).
var (
	releaseDir     = flag.String("release-dir", "", "directory with SHA256SUMS and "+BundleName)
	releaseVersion = flag.String("release-version", "", "release version (tag)")
)

// TestReleaseBundle verifies a freshly signed release directory with the
// verifier `seetok update` uses, so the release workflow fails before
// publishing a bundle that seetok could not verify. Skipped without flags.
func TestReleaseBundle(t *testing.T) {
	if *releaseDir == "" || *releaseVersion == "" {
		t.Skip("run with -release-dir and -release-version (make release-verify-signature)")
	}
	sums, err := os.ReadFile(filepath.Join(*releaseDir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := os.ReadFile(filepath.Join(*releaseDir, BundleName))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := EmbeddedTrustedRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.VerifyBundle(sums, bundle, ReleaseIdentity(*releaseVersion)); err != nil {
		t.Fatal(err)
	}
	r, err := ParseSums(sums)
	if err != nil || r.Version != *releaseVersion {
		t.Fatalf("SHA256SUMS lists version %q (%v), want %s", r.Version, err, *releaseVersion)
	}
}
