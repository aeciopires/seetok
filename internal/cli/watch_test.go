// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

var urlRe = regexp.MustCompile(`Dashboard: (http://\S+/)#token=([0-9a-zA-Z]+)`)

// waitURL returns the base URL and the session token printed by seetok.
func waitURL(t *testing.T, out *lockedBuf) (string, string) {
	t.Helper()
	for range 200 {
		if m := urlRe.FindStringSubmatch(out.String()); m != nil {
			return m[1], m[2]
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("no URL printed: %s", out.String())
	return "", ""
}

func getTok(url, tok string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Seetok-Token", tok)
	return http.DefaultClient.Do(req)
}

func TestDefaultRunWatchAndSecondInstance(t *testing.T) {
	e := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	out := &lockedBuf{}
	root := NewRoot()
	root.SetOut(out)
	logf := filepath.Join(e.home, "watch.log")
	root.SetArgs(append(append([]string{"--foreground", "--listen", "127.0.0.1:0", "--refresh-interval", "10s", "--metrics-listen", "127.0.0.1:0", "--log-file", logf}, e.args...), e.src()...))
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	url, tok := waitURL(t, out)
	if len(tok) != 64 {
		t.Fatalf("token %q", tok)
	}
	if r, err := http.Get(url + "api/v1/version"); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("data route without token: %v", err)
	}
	// The URL is printed only after the listener accepts connections.
	resp, err := http.Get(url + "healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v", err)
	}
	resp.Body.Close()
	// Wait for the startup collection.
	for range 100 {
		r, _ := getTok(url+"api/v1/status", tok)
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if strings.Contains(string(b), `"last_snapshot"`) && !strings.Contains(string(b), `"running":true`) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st, err := os.Stat(filepath.Join(e.data, "instance.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatal("runtime file missing or not 0600")
	}
	mr, err := http.Get(url + "metrics")
	if err == nil {
		b, _ := io.ReadAll(mr.Body)
		mr.Body.Close()
		if mr.StatusCode == 200 && strings.Contains(string(b), "seetok_usage_tokens_total") {
			t.Error("/metrics must be on --metrics-listen only")
		}
	}
	// A second seetok prints the running URL and exits 0.
	out2, err := run(t, append([]string{"--listen", "127.0.0.1:0"}, e.args...)...)
	if err != nil || !strings.Contains(out2, "already running") || !strings.Contains(out2, url+"#token="+tok) {
		t.Fatalf("second instance: %v %q", err, out2)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown hung")
	}
	if _, err := os.Stat(filepath.Join(e.data, "instance.json")); err == nil {
		t.Error("runtime file left after shutdown")
	}
	if logs, _ := os.ReadFile(logf); strings.Contains(string(logs), tok) {
		t.Error("the session token reached the log")
	}
	// serve: read-only over the catalog written above.
	ctx2, cancel2 := context.WithCancel(context.Background())
	out3 := &lockedBuf{}
	srv := NewRoot()
	srv.SetOut(out3)
	tokFile := filepath.Join(e.home, "token")
	fixed := strings.Repeat("ab", 20)
	os.WriteFile(tokFile, []byte(fixed+"\n"), 0o600)
	srv.SetArgs(append([]string{"serve", "--listen", "127.0.0.1:0", "--token-file", tokFile}, e.args...))
	done2 := make(chan error, 1)
	go func() { done2 <- srv.ExecuteContext(ctx2) }()
	url2, tok2 := waitURL(t, out3)
	if tok2 != fixed {
		t.Errorf("--token-file not used: %s", tok2)
	}
	if tok2 == tok {
		t.Error("token not rotated at restart")
	}
	r, err := http.Post(url2+"api/v1/refresh", "", nil)
	if err != nil || r.StatusCode != http.StatusForbidden {
		t.Errorf("serve refresh without origin: %v", r.StatusCode)
	}
	cancel2()
	<-done2
}

func TestNonLoopbackWarning(t *testing.T) {
	e := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	out := &lockedBuf{}
	logf := filepath.Join(e.home, "log.txt")
	root := NewRoot()
	root.SetOut(out)
	args := append([]string{"--foreground", "--listen", "0.0.0.0:0", "--refresh-interval", "0", "--log-file", logf, "--log-level", "warn"}, e.args...)
	args = append(args[:len(args)-0:len(args)], e.src()...)
	// --quiet would hide the warning: drop it.
	for i, a := range args {
		if a == "--quiet" {
			args = append(args[:i], args[i+1:]...)
			break
		}
	}
	root.SetArgs(args)
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	_, _ = waitURL(t, out)
	cancel()
	<-done
	data, _ := os.ReadFile(logf)
	if !strings.Contains(string(data), "the session token is the only access control") {
		t.Errorf("no warning in logs: %s", data)
	}
	// The warning reaches the terminal whatever the log level, like the URL.
	if !strings.Contains(out.String(), "Warning: listening beyond loopback") {
		t.Errorf("no warning on the terminal: %s", out.String())
	}
}
