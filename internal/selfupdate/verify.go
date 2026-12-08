// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package selfupdate

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "embed"
)

// Offline verification of the Sigstore bundle that the release workflow
// creates with `cosign sign-blob --bundle SHA256SUMS.sigstore.json` (keyless,
// GitHub Actions OIDC). Standard library only, no network: the Fulcio CA
// certificates and the Rekor public keys come from Sigstore's public trusted
// root, embedded at build time (refreshed with `make sigstore-root`).
//
// A bundle is accepted when:
//  1. the certificate chains to a Fulcio CA of the trusted root at the time
//     Rekor recorded the entry, for code signing;
//  2. the certificate was issued to this repository's release workflow for
//     the release tag (SAN URI) by GitHub Actions (Fulcio issuer extension);
//  3. its key signed the artifact (and the bundle's digest matches it);
//  4. a Rekor hashedrekord entry for exactly this artifact, signature and
//     certificate carries a signed entry timestamp valid under a trusted
//     Rekor key, and its time falls inside the certificate's validity.

//go:embed trusted_root.json
var trustedRootJSON []byte

// Issuer is the OIDC issuer of GitHub Actions tokens.
const Issuer = "https://token.actions.githubusercontent.com"

// ErrSignature is returned when the release signature does not verify.
var ErrSignature = errors.New("release signature verification failed")

// Identity is the signer a release must come from.
type Identity struct {
	SAN    string // certificate Subject Alternative Name (URI)
	Issuer string // OIDC issuer recorded by Fulcio
}

// ReleaseIdentity is the release workflow of this repository at tag version.
func ReleaseIdentity(version string) Identity {
	return Identity{SAN: "https://github.com/" + Repo + "/.github/workflows/release.yml@refs/tags/" + version, Issuer: Issuer}
}

// Fulcio certificate extensions holding the OIDC issuer: v2 (DER UTF8String)
// and the deprecated v1 (raw string).
var (
	oidIssuerV2 = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 8}
	oidIssuerV1 = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 1}
)

type validity struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

func (v validity) contains(t time.Time) bool {
	if s, err := time.Parse(time.RFC3339Nano, v.Start); err != nil || t.Before(s) {
		return false
	}
	if v.End == "" {
		return true
	}
	e, err := time.Parse(time.RFC3339Nano, v.End)
	return err == nil && !t.After(e)
}

type trustedRootDoc struct {
	MediaType string `json:"mediaType"`
	Tlogs     []struct {
		LogID struct {
			KeyID string `json:"keyId"`
		} `json:"logId"`
		PublicKey struct {
			RawBytes string   `json:"rawBytes"`
			ValidFor validity `json:"validFor"`
		} `json:"publicKey"`
	} `json:"tlogs"`
	CertificateAuthorities []struct {
		CertChain struct {
			Certificates []struct {
				RawBytes string `json:"rawBytes"`
			} `json:"certificates"`
		} `json:"certChain"`
		ValidFor validity `json:"validFor"`
	} `json:"certificateAuthorities"`
}

type tlogKey struct {
	keyID string // base64, as in bundles
	key   *ecdsa.PublicKey
	valid validity
}

type caChain struct {
	certs []*x509.Certificate // intermediates first, root last
	valid validity
}

// TrustedRoot is the parsed Sigstore trusted root.
type TrustedRoot struct {
	tlogs []tlogKey
	cas   []caChain
}

// ParseTrustedRoot parses a Sigstore trusted_root.json. Rekor keys that are
// not ECDSA (newer Rekor v2 logs) are skipped; at least one ECDSA Rekor key
// and one Fulcio CA are required.
func ParseTrustedRoot(data []byte) (*TrustedRoot, error) {
	var doc trustedRootDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("trusted root: %w", err)
	}
	if !strings.HasPrefix(doc.MediaType, "application/vnd.dev.sigstore.trustedroot+json") {
		return nil, fmt.Errorf("trusted root: unexpected media type %q", doc.MediaType)
	}
	tr := &TrustedRoot{}
	for _, t := range doc.Tlogs {
		der, err := b64(t.PublicKey.RawBytes)
		if err != nil {
			continue
		}
		pub, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			continue
		}
		if k, ok := pub.(*ecdsa.PublicKey); ok {
			tr.tlogs = append(tr.tlogs, tlogKey{keyID: t.LogID.KeyID, key: k, valid: t.PublicKey.ValidFor})
		}
	}
	for _, ca := range doc.CertificateAuthorities {
		var chain caChain
		for _, c := range ca.CertChain.Certificates {
			der, err := b64(c.RawBytes)
			if err != nil {
				return nil, fmt.Errorf("trusted root: CA certificate: %w", err)
			}
			cert, err := x509.ParseCertificate(der)
			if err != nil {
				return nil, fmt.Errorf("trusted root: CA certificate: %w", err)
			}
			chain.certs = append(chain.certs, cert)
		}
		if len(chain.certs) > 0 {
			chain.valid = ca.ValidFor
			tr.cas = append(tr.cas, chain)
		}
	}
	if len(tr.tlogs) == 0 || len(tr.cas) == 0 {
		return nil, errors.New("trusted root: no ECDSA Rekor key or no Fulcio CA")
	}
	return tr, nil
}

// EmbeddedTrustedRoot is the trusted root built into this binary.
func EmbeddedTrustedRoot() (*TrustedRoot, error) { return ParseTrustedRoot(trustedRootJSON) }

type bundleDoc struct {
	MediaType            string `json:"mediaType"`
	VerificationMaterial struct {
		Certificate *struct {
			RawBytes string `json:"rawBytes"`
		} `json:"certificate"`
		X509CertificateChain *struct {
			Certificates []struct {
				RawBytes string `json:"rawBytes"`
			} `json:"certificates"`
		} `json:"x509CertificateChain"`
		TlogEntries []struct {
			LogIndex string `json:"logIndex"`
			LogID    struct {
				KeyID string `json:"keyId"`
			} `json:"logId"`
			KindVersion struct {
				Kind    string `json:"kind"`
				Version string `json:"version"`
			} `json:"kindVersion"`
			IntegratedTime string `json:"integratedTime"`
			Promise        *struct {
				SignedEntryTimestamp string `json:"signedEntryTimestamp"`
			} `json:"inclusionPromise"`
			CanonicalizedBody string `json:"canonicalizedBody"`
		} `json:"tlogEntries"`
	} `json:"verificationMaterial"`
	MessageSignature *struct {
		MessageDigest *struct {
			Algorithm string `json:"algorithm"`
			Digest    string `json:"digest"`
		} `json:"messageDigest"`
		Signature string `json:"signature"`
	} `json:"messageSignature"`
}

// hashedrekord body (Rekor v1, kind hashedrekord 0.0.1).
type rekordBody struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Spec       struct {
		Data struct {
			Hash struct {
				Algorithm string `json:"algorithm"`
				Value     string `json:"value"`
			} `json:"hash"`
		} `json:"data"`
		Signature struct {
			Content   string `json:"content"`
			PublicKey struct {
				Content string `json:"content"`
			} `json:"publicKey"`
		} `json:"signature"`
	} `json:"spec"`
}

func fail(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrSignature, fmt.Sprintf(format, a...))
}

// VerifyBundle checks a Sigstore bundle for artifact against tr and id.
func (tr *TrustedRoot) VerifyBundle(artifact, bundleJSON []byte, id Identity) error {
	var b bundleDoc
	if err := json.Unmarshal(bundleJSON, &b); err != nil {
		return fail("bundle: %v", err)
	}
	if !strings.HasPrefix(b.MediaType, "application/vnd.dev.sigstore.bundle") {
		return fail("unexpected bundle media type %q", b.MediaType)
	}
	if b.MessageSignature == nil {
		return fail("the bundle has no message signature")
	}
	digest := sha256.Sum256(artifact)
	if md := b.MessageSignature.MessageDigest; md != nil {
		d, err := b64(md.Digest)
		if md.Algorithm != "SHA2_256" || err != nil || !bytes.Equal(d, digest[:]) {
			return fail("the signed digest is not the SHA-256 of SHA256SUMS")
		}
	}
	sig, err := b64(b.MessageSignature.Signature)
	if err != nil || len(sig) == 0 {
		return fail("signature: not base64")
	}
	certDER, err := leafDER(&b)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return fail("certificate: %v", err)
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return fail("certificate key is not ECDSA")
	}
	if !ecdsa.VerifyASN1(pub, digest[:], sig) {
		return fail("the signature does not match SHA256SUMS")
	}
	when, err := tr.verifyTlog(&b, digest[:], sig, certDER)
	if err != nil {
		return err
	}
	if when.Before(cert.NotBefore) || when.After(cert.NotAfter) {
		return fail("the transparency log time %s is outside the certificate validity", when.UTC().Format(time.RFC3339))
	}
	if err := tr.verifyChain(cert, when); err != nil {
		return err
	}
	return checkIdentity(cert, id)
}

func leafDER(b *bundleDoc) ([]byte, error) {
	vm := b.VerificationMaterial
	var raw string
	switch {
	case vm.Certificate != nil:
		raw = vm.Certificate.RawBytes
	case vm.X509CertificateChain != nil && len(vm.X509CertificateChain.Certificates) > 0:
		raw = vm.X509CertificateChain.Certificates[0].RawBytes
	default:
		return nil, fail("the bundle has no certificate (only keyless signatures are accepted)")
	}
	der, err := b64(raw)
	if err != nil {
		return nil, fail("certificate: not base64")
	}
	return der, nil
}

// verifyTlog finds a Rekor entry for this artifact, signature and
// certificate whose signed entry timestamp verifies with a trusted Rekor key,
// and returns its integrated time.
func (tr *TrustedRoot) verifyTlog(b *bundleDoc, digest, sig, certDER []byte) (time.Time, error) {
	last := fail("the bundle has no transparency log entry")
	for _, e := range b.VerificationMaterial.TlogEntries {
		if e.KindVersion.Kind != "hashedrekord" || e.KindVersion.Version != "0.0.1" {
			last = fail("unsupported transparency log entry %s %s", e.KindVersion.Kind, e.KindVersion.Version)
			continue
		}
		if e.Promise == nil {
			last = fail("the transparency log entry has no signed entry timestamp")
			continue
		}
		it, err1 := strconv.ParseInt(e.IntegratedTime, 10, 64)
		idx, err2 := strconv.ParseInt(e.LogIndex, 10, 64)
		if err1 != nil || err2 != nil {
			last = fail("transparency log entry: bad time or index")
			continue
		}
		when := time.Unix(it, 0)
		i := slices.IndexFunc(tr.tlogs, func(k tlogKey) bool { return k.keyID == e.LogID.KeyID && k.valid.contains(when) })
		if i < 0 {
			last = fail("the transparency log %s is not in the trusted root (run `make sigstore-root` and rebuild)", e.LogID.KeyID)
			continue
		}
		keyID, _ := b64(e.LogID.KeyID)
		payload := fmt.Sprintf(`{"body":%q,"integratedTime":%d,"logID":%q,"logIndex":%d}`, e.CanonicalizedBody, it, hex.EncodeToString(keyID), idx)
		set, err := b64(e.Promise.SignedEntryTimestamp)
		h := sha256.Sum256([]byte(payload))
		if err != nil || !ecdsa.VerifyASN1(tr.tlogs[i].key, h[:], set) {
			last = fail("the signed entry timestamp does not verify with the Rekor key")
			continue
		}
		if err := matchBody(e.CanonicalizedBody, digest, sig, certDER); err != nil {
			last = err
			continue
		}
		return when, nil
	}
	return time.Time{}, last
}

// matchBody checks that the logged entry is about this artifact, signature
// and certificate.
func matchBody(body64 string, digest, sig, certDER []byte) error {
	raw, err := b64(body64)
	if err != nil {
		return fail("transparency log body: not base64")
	}
	var body rekordBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return fail("transparency log body: %v", err)
	}
	s := body.Spec
	if body.Kind != "hashedrekord" || s.Data.Hash.Algorithm != "sha256" || s.Data.Hash.Value != hex.EncodeToString(digest) {
		return fail("the transparency log entry is about another artifact")
	}
	if logged, err := b64(s.Signature.Content); err != nil || !bytes.Equal(logged, sig) {
		return fail("the transparency log entry has another signature")
	}
	pemBytes, err := b64(s.Signature.PublicKey.Content)
	if err != nil {
		return fail("transparency log certificate: not base64")
	}
	blk, _ := pem.Decode(pemBytes)
	if blk == nil || !bytes.Equal(blk.Bytes, certDER) {
		return fail("the transparency log entry has another certificate")
	}
	return nil
}

// verifyChain checks cert against the Fulcio CAs valid at when.
func (tr *TrustedRoot) verifyChain(cert *x509.Certificate, when time.Time) error {
	for _, ca := range tr.cas {
		if !ca.valid.contains(when) {
			continue
		}
		roots, inter := x509.NewCertPool(), x509.NewCertPool()
		roots.AddCert(ca.certs[len(ca.certs)-1])
		for _, c := range ca.certs[:len(ca.certs)-1] {
			inter.AddCert(c)
		}
		if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, CurrentTime: when,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}}); err == nil {
			return nil
		}
	}
	return fail("the certificate does not chain to a trusted Fulcio CA")
}

func checkIdentity(cert *x509.Certificate, id Identity) error {
	if !slices.ContainsFunc(cert.URIs, func(u *url.URL) bool { return u.String() == id.SAN }) {
		return fail("the certificate was not issued to %s", id.SAN)
	}
	issuer := ""
	for _, ext := range cert.Extensions {
		switch {
		case ext.Id.Equal(oidIssuerV2):
			var s string
			if rest, err := asn1.Unmarshal(ext.Value, &s); err == nil && len(rest) == 0 {
				issuer = s
			}
		case ext.Id.Equal(oidIssuerV1) && issuer == "":
			issuer = string(ext.Value)
		}
	}
	if issuer != id.Issuer {
		return fail("the certificate issuer is %q, not %s", issuer, id.Issuer)
	}
	return nil
}

// b64 decodes standard or URL-safe base64, padded or not (protobuf JSON
// accepts both).
func b64(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not base64")
}
