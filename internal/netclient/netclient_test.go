// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package netclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type recorder struct{ reqs []*http.Request }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.reqs = append(r.reqs, req)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{}, Request: req}, nil
}

// TestNetworkAllowList: only allow-listed GETs, no cookies or credentials,
// nothing at all with --offline.
func TestNetworkAllowList(t *testing.T) {
	AllowGET("allowed.example")
	rec := &recorder{}
	c := New(Options{Transport: rec})
	ctx := context.Background()

	if _, err := c.Get(ctx, "https://allowed.example/page", 100); err != nil {
		t.Fatalf("allowed GET failed: %v", err)
	}
	if ua := rec.reqs[0].Header.Get("User-Agent"); !strings.HasPrefix(ua, "seetok/") {
		t.Errorf("User-Agent %q", ua)
	}
	for _, u := range []string{"https://evil.example/x", "http://allowed.example/x", "https://user:pw@allowed.example/x"} {
		if _, err := c.Get(ctx, u, 100); err == nil {
			t.Errorf("GET %s allowed", u)
		}
	}
	// Credentials are refused even to allowed hosts.
	for _, h := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
		req, _ := http.NewRequest(http.MethodGet, "https://allowed.example/x", nil)
		req.Header.Set(h, "x")
		if err := Check(req, false); !errors.Is(err, ErrCredentials) {
			t.Errorf("%s header: %v", h, err)
		}
	}
	// GET only: every other method is refused, even to allowed hosts.
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req, _ := http.NewRequest(m, "https://allowed.example/x", nil)
		if err := Check(req, false); err == nil {
			t.Errorf("%s allowed", m)
		}
	}
	// Offline: nothing leaves.
	n := len(rec.reqs)
	off := New(Options{Transport: rec, Offline: true})
	if _, err := off.Get(ctx, "https://allowed.example/page", 100); !errors.Is(err, ErrOffline) {
		t.Errorf("offline GET: %v", err)
	}
	if len(rec.reqs) != n {
		t.Error("offline client made a request")
	}
	// Size cap.
	if _, err := c.Get(ctx, "https://allowed.example/page", 1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("size cap: %v", err)
	}
	if !strings.Contains(strings.Join(AllowedHosts(), ","), "allowed.example") {
		t.Error("AllowedHosts")
	}
}
