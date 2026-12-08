// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package sigstoretest is a fake Sigstore for tests: a Fulcio-like CA (root
// and intermediate) and a Rekor-like log key that issue keyless Sigstore
// bundles (v0.3, hashedrekord 0.0.1 with a signed entry timestamp) shaped
// like the ones `cosign sign-blob --bundle` writes. It is test-only code.
package sigstoretest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"strconv"
	"testing"
	"time"
)

// Issuer is the GitHub Actions OIDC issuer.
const Issuer = "https://token.actions.githubusercontent.com"

var oidIssuerV2 = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 8}

// Sigstore is a fake CA plus a fake transparency log.
type Sigstore struct {
	// CAStart is the start of the CA validity in the trusted root (default
	// a day ago).
	CAStart time.Time

	t                *testing.T
	root, inter      *x509.Certificate
	interKey, logKey *ecdsa.PrivateKey
	rootDER          []byte
	interDER         []byte
	logIndex         int64
}

// New creates a fake Sigstore whose CA is valid from a day ago for a year.
func New(t *testing.T) *Sigstore {
	t.Helper()
	s := &Sigstore{t: t}
	now := time.Now()
	rootKey := key(t)
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-fulcio-root"},
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	s.rootDER = mustCert(t, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	s.root, _ = x509.ParseCertificate(s.rootDER)
	s.interKey = key(t)
	interTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "test-fulcio-intermediate"},
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	s.interDER = mustCert(t, interTmpl, s.root, &s.interKey.PublicKey, rootKey)
	s.inter, _ = x509.ParseCertificate(s.interDER)
	s.logKey = key(t)
	return s
}

// TrustedRoot is a trusted_root.json with this CA and log key.
func (s *Sigstore) TrustedRoot() []byte {
	pub, err := x509.MarshalPKIXPublicKey(&s.logKey.PublicKey)
	if err != nil {
		s.t.Fatal(err)
	}
	start := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	caStart := start
	if !s.CAStart.IsZero() {
		caStart = s.CAStart.UTC().Format(time.RFC3339)
	}
	doc := map[string]any{
		"mediaType": "application/vnd.dev.sigstore.trustedroot+json;version=0.1",
		"tlogs": []any{map[string]any{
			"baseUrl":       "https://rekor.test",
			"hashAlgorithm": "SHA2_256",
			"publicKey": map[string]any{
				"rawBytes": base64.StdEncoding.EncodeToString(pub), "keyDetails": "PKIX_ECDSA_P256_SHA_256",
				"validFor": map[string]any{"start": start},
			},
			"logId": map[string]any{"keyId": s.LogID()},
		}},
		"certificateAuthorities": []any{map[string]any{
			"uri": "https://fulcio.test",
			"certChain": map[string]any{"certificates": []any{
				map[string]any{"rawBytes": base64.StdEncoding.EncodeToString(s.interDER)},
				map[string]any{"rawBytes": base64.StdEncoding.EncodeToString(s.rootDER)},
			}},
			"validFor": map[string]any{"start": caStart},
		}},
	}
	b, err := json.Marshal(doc)
	if err != nil {
		s.t.Fatal(err)
	}
	return b
}

// LogID is the base64 SHA-256 of the log's public key (as in bundles).
func (s *Sigstore) LogID() string {
	pub, _ := x509.MarshalPKIXPublicKey(&s.logKey.PublicKey)
	h := sha256.Sum256(pub)
	return base64.StdEncoding.EncodeToString(h[:])
}

// Options shape a bundle; zero values mean a valid release signature.
type Options struct {
	SAN    string    // certificate SAN URI (required)
	Issuer string    // OIDC issuer; default Issuer
	Time   time.Time // integrated time; default now
	// CertTime centers the certificate validity (default Time).
	CertTime time.Time
	// Log changes the logged hashedrekord body before the log signs it.
	Log func(body map[string]any)
}

// Bundle signs artifact and returns a Sigstore bundle (JSON).
func (s *Sigstore) Bundle(artifact []byte, o Options) []byte {
	t := s.t
	if o.Issuer == "" {
		o.Issuer = Issuer
	}
	if o.Time.IsZero() {
		o.Time = time.Now()
	}
	if o.CertTime.IsZero() {
		o.CertTime = o.Time
	}
	leafKey := key(t)
	san, err := url.Parse(o.SAN)
	if err != nil {
		t.Fatal(err)
	}
	iss, err := asn1.MarshalWithParams(o.Issuer, "utf8")
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		NotBefore:    o.CertTime.Add(-time.Minute), NotAfter: o.CertTime.Add(9 * time.Minute),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		URIs:            []*url.URL{san},
		ExtraExtensions: []pkix.Extension{{Id: oidIssuerV2, Value: iss}},
	}
	leafDER := mustCert(t, leafTmpl, s.inter, &leafKey.PublicKey, s.interKey)
	digest := sha256.Sum256(artifact)
	sig, err := ecdsa.SignASN1(rand.Reader, leafKey, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	logged := map[string]any{
		"apiVersion": "0.0.1", "kind": "hashedrekord",
		"spec": map[string]any{
			"data": map[string]any{"hash": map[string]any{"algorithm": "sha256", "value": hex.EncodeToString(digest[:])}},
			"signature": map[string]any{
				"content":   base64.StdEncoding.EncodeToString(sig),
				"publicKey": map[string]any{"content": base64.StdEncoding.EncodeToString(certPEM)},
			},
		},
	}
	if o.Log != nil {
		o.Log(logged)
	}
	body, err := json.Marshal(logged)
	if err != nil {
		t.Fatal(err)
	}
	s.logIndex++
	body64 := base64.StdEncoding.EncodeToString(body)
	logIDRaw, _ := base64.StdEncoding.DecodeString(s.LogID())
	payload := fmt.Sprintf(`{"body":%q,"integratedTime":%d,"logID":%q,"logIndex":%d}`, body64, o.Time.Unix(), hex.EncodeToString(logIDRaw), s.logIndex)
	ph := sha256.Sum256([]byte(payload))
	set, err := ecdsa.SignASN1(rand.Reader, s.logKey, ph[:])
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{
		"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": map[string]any{
			"certificate": map[string]any{"rawBytes": base64.StdEncoding.EncodeToString(leafDER)},
			"tlogEntries": []any{map[string]any{
				"logIndex":          strconv.FormatInt(s.logIndex, 10),
				"logId":             map[string]any{"keyId": s.LogID()},
				"kindVersion":       map[string]any{"kind": "hashedrekord", "version": "0.0.1"},
				"integratedTime":    strconv.FormatInt(o.Time.Unix(), 10),
				"inclusionPromise":  map[string]any{"signedEntryTimestamp": base64.StdEncoding.EncodeToString(set)},
				"canonicalizedBody": body64,
			}},
		},
		"messageSignature": map[string]any{
			"messageDigest": map[string]any{"algorithm": "SHA2_256", "digest": base64.StdEncoding.EncodeToString(digest[:])},
			"signature":     base64.StdEncoding.EncodeToString(sig),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func key(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func mustCert(t *testing.T, tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, signer *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	return der
}
