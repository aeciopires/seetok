// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/testutil"
)

type fakeNet struct{ hosts []string }

func (f *fakeNet) RoundTrip(r *http.Request) (*http.Response, error) {
	f.hosts = append(f.hosts, r.URL.Hostname())
	var data []byte
	var err error
	switch r.URL.Hostname() {
	case "raw.githubusercontent.com":
		data = []byte(strings.Replace(string(pricing.Embedded()), "version: "+pricing.EmbeddedVersion(), "version: 2099-01-01.1", 1))
	case "olinda.bcb.gov.br":
		data, err = os.ReadFile(testutil.Testdata("prices", "ptax-2026-12-06.json"))
	default:
		err = os.ErrNotExist
	}
	if err != nil {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data))), Request: r}, nil
}

func TestPricesUpdateAndMaintenance(t *testing.T) {
	e := setup(t)
	fn := &fakeNet{}
	transport = fn
	defer func() { transport = nil }()
	online := []string{"--data-dir", e.data, "--log-format", "text", "--quiet", "--timezone", "UTC", "--currency", "BRL"}
	out, err := run(t, append([]string{"prices", "update", "--fx"}, online...)...)
	if err != nil || !strings.Contains(out, "updated to 2099-01-01.1") || !strings.Contains(out, "1 USD = 5.69340 BRL") {
		t.Fatalf("%v\n%s", err, out)
	}
	n := len(fn.hosts)
	// collect runs maintenance: nothing is due, so no request is made.
	out, err = run(t, append(append([]string{"collect", "--summary", "--period", "week"}, online...), e.src()...)...)
	if err != nil || !strings.Contains(out, "BRL") || !strings.Contains(out, "week of") {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(fn.hosts) != n {
		t.Fatalf("maintenance fetched again: %v", fn.hosts[n:])
	}
	out, err = run(t, append([]string{"prices", "show"}, online...)...)
	if err != nil || !strings.Contains(out, "2099-01-01.1 (downloaded)") {
		t.Fatalf("%v\n%s", err, out)
	}
	// Only allow-listed hosts were contacted.
	for _, h := range fn.hosts {
		if !slices.Contains([]string{"raw.githubusercontent.com", "olinda.bcb.gov.br"}, h) {
			t.Errorf("contacted %s", h)
		}
	}
	// --offline: no request at all.
	if _, err := run(t, append(append([]string{"collect", "--offline"}, online...), e.src()...)...); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, append([]string{"prices", "update"}, online...)...); err != nil || !strings.Contains(out, "up to date") && !strings.Contains(out, "downloaded") {
		t.Fatal(err, out)
	}
}

func TestHelpers(t *testing.T) {
	if trim("1.500000") != "1.5" || trim("") != "-" || prefix("a", "") != "" || fmtWhen(timeZero()) != "-" {
		t.Error("helpers")
	}
}

func timeZero() time.Time { return time.Time{} }
