// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// envTestMain makes the test binary behave as the seetok binary: the default
// run re-executes itself (detach.go), and here "itself" is the test binary.
const envTestMain = "SEETOK_TEST_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(envTestMain) == "1" {
		if err := NewRoot().ExecuteContext(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "seetok:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	// `make test` runs in a container: test the host behavior. Logs of tests
	// that set no --log-file go to a temporary file, never /tmp/seetok.log.
	inContainer = func() bool { return false }
	dir, err := os.MkdirTemp("", "seetok-cli-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Setenv("SEETOK_LOG_FILE", filepath.Join(dir, "seetok.log"))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// detachArgs prepares a background start whose child runs args.
func detachArgs(t *testing.T, e env, logf string) []string {
	t.Helper()
	t.Setenv(envTestMain, "1")
	if err := os.MkdirAll(filepath.Dir(logf), 0o700); err != nil {
		t.Fatal(err)
	}
	args := append(append([]string{"--listen", "127.0.0.1:0", "--refresh-interval", "0", "--log-file", logf}, e.args...), e.src()...)
	old := selfArgs
	selfArgs = func() []string { return args }
	t.Cleanup(func() { selfArgs = old })
	return args
}

func TestDefaultRunDetachesAndStops(t *testing.T) {
	e := setup(t)
	logf := filepath.Join(e.home, "logs", "seetok.log")
	args := detachArgs(t, e, logf)
	out, err := run(t, args...)
	if err != nil {
		t.Fatalf("default run: %v %q", err, out)
	}
	if !strings.Contains(out, "runs in the background (PID ") || !strings.Contains(out, "seetok stop") || !strings.Contains(out, logf) {
		t.Fatalf("no background notice: %q", out)
	}
	m := urlRe.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no URL: %q", out)
	}
	url, tok := m[1], m[2]
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_, _ = run(t, append([]string{"stop"}, e.args...)...)
		}
	})
	// The parent returned, the server still answers.
	resp, err := http.Get(url + "healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz after the parent returned: %v", err)
	}
	resp.Body.Close()
	// A second default run finds it instead of starting another one.
	out2, err := run(t, args...)
	if err != nil || !strings.Contains(out2, "already running") || !strings.Contains(out2, url+"#token="+tok) || strings.Contains(out2, "runs in the background") {
		t.Fatalf("second run: %v %q", err, out2)
	}
	out3, err := run(t, append([]string{"stop"}, e.args...)...)
	if err != nil || !strings.Contains(out3, "seetok stopped") {
		t.Fatalf("stop: %v %q", err, out3)
	}
	stopped = true
	if _, err := http.Get(url + "healthz"); err == nil {
		t.Error("server still answers after stop")
	}
	if _, err := os.Stat(filepath.Join(e.data, "instance.json")); err == nil {
		t.Error("runtime file left after stop")
	}
	if logs, err := os.ReadFile(logf); err != nil || strings.Contains(string(logs), tok) {
		t.Errorf("log missing or holds the session token: %v", err)
	}
	if st, err := os.Stat(logf); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("log file mode: %v", err)
	}
	out4, err := run(t, append([]string{"stop"}, e.args...)...)
	if err != nil || !strings.Contains(out4, "not running") {
		t.Fatalf("stop when stopped: %v %q", err, out4)
	}
}

func TestDetachReportsChildFailure(t *testing.T) {
	e := setup(t)
	logf := filepath.Join(e.home, "logs", "seetok.log")
	args := detachArgs(t, e, logf)
	// The child refuses a data directory writable by others.
	if err := os.MkdirAll(e.data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(e.data, 0o777); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, args...)
	if err == nil || !strings.Contains(err.Error(), "stopped before the dashboard was ready") || !strings.Contains(err.Error(), "writable by other users") {
		t.Fatalf("want the child's error, got %v %q", err, out)
	}
}

func TestInContainerOverride(t *testing.T) {
	t.Setenv("SEETOK_CONTAINER", "1")
	if !detectContainer() {
		t.Error("SEETOK_CONTAINER=1 must mean a container")
	}
	t.Setenv("SEETOK_CONTAINER", "0")
	if detectContainer() {
		t.Error("SEETOK_CONTAINER=0 must override the detection")
	}
}

func TestOpenLogFileRotates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	p := filepath.Join(dir, "seetok.log")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, MaxLogBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openLogFile(p)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if st, _ := os.Stat(p); st == nil || st.Size() != 0 {
		t.Error("log not rotated")
	}
	if _, err := os.Stat(p + ".1"); err != nil {
		t.Error("no .1 after rotation")
	}
	// A symbolic link or a FIFO (planted in a shared /tmp) is refused.
	link := filepath.Join(dir, "link.log")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if _, err := openLogFile(link); err == nil {
		t.Error("symlinked log file accepted")
	}
	fifo := filepath.Join(dir, "fifo.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openLogFile(fifo); err == nil {
		t.Error("FIFO accepted as log file")
	}
	// A loose mode is tightened to 0600.
	loose := filepath.Join(dir, "loose.log")
	if err := os.WriteFile(loose, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err = openLogFile(loose)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if st, _ := os.Stat(loose); st == nil || st.Mode().Perm() != 0o600 {
		t.Error("log mode not tightened to 0600")
	}
}

// TestDefaultLogFileFallsBackToStderr: an unusable default log file (here a
// directory in its place) does not stop seetok; an explicit one does.
func TestDefaultLogFileFallsBackToStderr(t *testing.T) {
	e := setup(t)
	t.Setenv("SEETOK_LOG_FILE", "")
	bad := filepath.Join(e.home, "taken")
	if err := os.MkdirAll(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	old := defaultLogFile
	defaultLogFile = bad
	t.Cleanup(func() { defaultLogFile = old })
	if out, err := run(t, append([]string{"collect"}, append(e.args, e.src()...)...)...); err != nil {
		t.Fatalf("collect with an unusable default log file: %v %q", err, out)
	}
	if _, err := run(t, append([]string{"collect", "--log-file", bad}, append(e.args, e.src()...)...)...); err == nil || !strings.Contains(err.Error(), "log file") {
		t.Errorf("explicit unusable log file: %v", err)
	}
	// Without a log file the default run cannot start in the background.
	if _, err := run(t, append([]string{"--listen", "127.0.0.1:0"}, append(e.args, e.src()...)...)...); err == nil || !strings.Contains(err.Error(), "without a log file") {
		t.Errorf("background start without a log file: %v", err)
	}
}
