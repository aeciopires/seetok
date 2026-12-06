// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package netclient is the only way seetok dials out. It enforces a fixed host
// allow-list, GET only, no cookies, no
// credentials, a response size cap and --offline (plan 7.6 rule 10).
package netclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aeciopires/seetok/internal/version"
)

// Errors returned by the guard.
var (
	ErrOffline       = errors.New("network disabled (--offline)")
	ErrHostNotAllow  = errors.New("host not in the allow-list")
	ErrMethodNotAllo = errors.New("method not allowed")
	ErrCredentials   = errors.New("request carries cookies or credentials")
	ErrTooLarge      = errors.New("response too large")
)

var (
	mu       sync.Mutex
	getHosts = map[string]bool{}
)

// AllowGET adds hosts that may receive GET requests (registered by the price
// fetcher bricks and the currency package at init time).
func AllowGET(hosts ...string) {
	mu.Lock()
	defer mu.Unlock()
	for _, h := range hosts {
		getHosts[strings.ToLower(h)] = true
	}
}

// AllowedHosts lists the GET allow-list (for docs and doctor).
func AllowedHosts() []string {
	mu.Lock()
	defer mu.Unlock()
	out := make([]string, 0, len(getHosts))
	for h := range getHosts {
		out = append(out, h)
	}
	slices.Sort(out)
	return out
}

func allowed(method, host string) bool {
	mu.Lock()
	defer mu.Unlock()
	host = strings.ToLower(host)
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	return getHosts[host]
}

// Client is a guarded HTTP client.
type Client struct {
	hc      *http.Client
	offline bool
	log     *slog.Logger
}

// Options configure a Client.
type Options struct {
	Offline   bool
	Timeout   time.Duration
	Transport http.RoundTripper // nil = a fresh http.Transport (tests inject one)
	Logger    *slog.Logger
}

// New returns a guarded client.
func New(o Options) *Client {
	base := o.Transport
	if base == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.Proxy = http.ProxyFromEnvironment
		base = t
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	g := &guard{base: base, offline: o.Offline}
	return &Client{
		hc: &http.Client{
			Transport: g,
			Timeout:   o.Timeout,
			Jar:       nil, // never keep cookies
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				return nil // the guard re-checks every hop
			},
		},
		offline: o.Offline,
		log:     o.Logger,
	}
}

// Offline reports whether the client refuses every request.
func (c *Client) Offline() bool { return c.offline }

// Get fetches a URL with the size cap and returns the body.
func (c *Client) Get(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	return c.do(req, maxBytes)
}

// Response is the result of a conditional GET.
type Response struct {
	Body        []byte
	ETag        string
	NotModified bool
}

// GetConditional fetches a URL with If-None-Match. A 304 answer returns
// NotModified and no body.
func (c *Client) GetConditional(ctx context.Context, rawURL, etag string, maxBytes int64) (Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Response{}, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	start := time.Now()
	resp, err := c.hc.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	c.log.Info("outbound request", "component", "netclient", "host", req.URL.Hostname(), "status", resp.StatusCode, "duration", time.Since(start))
	if resp.StatusCode == http.StatusNotModified {
		return Response{NotModified: true, ETag: etag}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Response{}, fmt.Errorf("%s: HTTP %d", req.URL.Hostname(), resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return Response{}, err
	}
	if int64(len(data)) > maxBytes {
		return Response{}, ErrTooLarge
	}
	return Response{Body: data, ETag: resp.Header.Get("ETag")}, nil
}

func (c *Client) do(req *http.Request, maxBytes int64) ([]byte, error) {
	start := time.Now()
	resp, err := c.hc.Do(req)
	if err != nil {
		c.log.Debug("outbound request failed", "component", "netclient", "host", req.URL.Hostname(), "duration", time.Since(start))
		return nil, err
	}
	defer resp.Body.Close()
	c.log.Info("outbound request", "component", "netclient", "host", req.URL.Hostname(), "status", resp.StatusCode, "duration", time.Since(start))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s: HTTP %d", req.URL.Hostname(), resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrTooLarge
	}
	return data, nil
}

type guard struct {
	base    http.RoundTripper
	offline bool
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := Check(req, g.offline); err != nil {
		return nil, err
	}
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", version.UserAgent())
	return g.base.RoundTrip(req)
}

// Check validates a request against the policy. Exported for tests.
func Check(req *http.Request, offline bool) error {
	if offline {
		return ErrOffline
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("%w: scheme %q", ErrHostNotAllow, req.URL.Scheme)
	}
	if req.URL.User != nil || req.Header.Get("Authorization") != "" ||
		req.Header.Get("Cookie") != "" || len(req.Cookies()) > 0 || req.Header.Get("Proxy-Authorization") != "" {
		return ErrCredentials
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return ErrMethodNotAllo
	}
	if !allowed(req.Method, req.URL.Hostname()) {
		return fmt.Errorf("%w: %s %s", ErrHostNotAllow, req.Method, req.URL.Hostname())
	}
	return nil
}
