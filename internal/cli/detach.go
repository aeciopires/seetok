// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/aeciopires/seetok/internal/server"
)

// The default run gives the terminal back: the process re-executes itself in
// a new session with envDetachedChild set and its stderr on the log file. The
// child writes what the user must see (warnings, the dashboard URL with its
// token) to the pipe on fd 3, never to the log, and closes it once the
// dashboard is ready; the parent relays it and exits.
const (
	envDetachedChild = "SEETOK_DETACHED_CHILD"
	readyFD          = 3
	// MaxLogBytes is the size above which the log file is rotated to .1 when
	// a background process starts.
	MaxLogBytes = 10 << 20
	// StopTimeout bounds `seetok stop`.
	StopTimeout = 30 * time.Second
)

// inContainer reports whether seetok runs in a container: there it stays in
// the foreground and logs to stdout. SEETOK_CONTAINER (set in the image)
// overrides the detection.
var inContainer = detectContainer

func detectContainer() bool {
	if v := os.Getenv("SEETOK_CONTAINER"); v != "" {
		b, err := strconv.ParseBool(v)
		return err == nil && b
	}
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// selfArgs are the arguments the background child is started with.
var selfArgs = func() []string { return os.Args[1:] }

// shouldDetach decides whether the default run starts in the background.
func (a *app) shouldDetach() bool {
	return !a.cfg.Foreground && !inContainer() && os.Getenv(envDetachedChild) == ""
}

// adoptReadyPipe makes the background child write its user-facing output to
// the pipe inherited from the parent.
func (a *app) adoptReadyPipe() {
	if os.Getenv(envDetachedChild) == "" {
		return
	}
	_ = os.Unsetenv(envDetachedChild)
	if f := os.NewFile(readyFD, "ready"); f != nil {
		a.ready, a.out = f, f
	}
}

// closeReady tells the parent that startup is over.
func (a *app) closeReady() {
	if a.ready != nil {
		_ = a.ready.Close()
		a.ready, a.out = nil, io.Discard
	}
}

// openLogFile opens the log file for appending, rotating it to .1 above
// MaxLogBytes. The default lives in the shared /tmp, so the file must be a
// regular file of this user (no symlink, FIFO or another user's file); it is
// created 0600 and tightened to 0600 if needed.
func openLogFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() || !ownedByMe(st) {
			return nil, fmt.Errorf("%s is not a regular file owned by you", path)
		}
		if st.Size() > MaxLogBytes {
			_ = os.Rename(path, path+".1")
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !ownedByMe(st) {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file owned by you", path)
	}
	if st.Mode().Perm()&0o077 != 0 {
		_ = f.Chmod(0o600)
	}
	return f, nil
}

func ownedByMe(st os.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == os.Getuid()
}

// detach starts the background process and returns once its dashboard is
// ready (or it failed).
func (a *app) detach(ctx context.Context) error {
	// The child's stderr goes to the log file opened by newApp.
	lf, logPath := a.logFile, a.cfg.LogFile
	if lf == nil {
		return fmt.Errorf("cannot start in the background without a log file (%s): set --log-file, SEETOK_LOG_FILE or log_file, or use --foreground", logPath)
	}
	var offset int64
	if st, err := lf.Stat(); err == nil {
		offset = st.Size()
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	exe, err := os.Executable()
	if err != nil {
		_ = w.Close()
		return err
	}
	// WithoutCancel: the child outlives this process and must never be killed
	// by a canceled parent context.
	c := exec.CommandContext(context.WithoutCancel(ctx), exe, selfArgs()...)
	c.Env = append(os.Environ(), envDetachedChild+"=1")
	c.Stderr = lf // stdin and stdout: /dev/null
	c.ExtraFiles = []*os.File{w}
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = c.Start()
	_ = w.Close()
	if err != nil {
		return fmt.Errorf("start the background process: %w", err)
	}
	out, _ := io.ReadAll(r) // EOF: the child closed the pipe or exited
	if !strings.Contains(string(out), "Dashboard: ") {
		_ = c.Wait()
		return fmt.Errorf("the background process stopped before the dashboard was ready (log: %s)%s", logPath, logTail(logPath, offset))
	}
	pid := c.Process.Pid
	_ = c.Process.Release()
	_, _ = a.out.Write(out)
	if !strings.Contains(string(out), "already running") {
		fmt.Fprintf(a.out, "seetok runs in the background (PID %d). Logs: %s. Stop it with: seetok stop\n", pid, logPath)
	}
	return nil
}

// logTail returns the last lines the child wrote to the log after offset.
func logTail(path string, offset int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	if len(lines) == 0 || lines[0] == "" {
		return ""
	}
	return ":\n" + strings.Join(lines, "\n")
}

// runStop stops the instance recorded in the runtime file with SIGTERM (the
// same graceful shutdown as Ctrl+C) and waits for it to exit.
func runStop(cmd *cobra.Command, f *flagSet) error {
	a, err := newApp(cmd, f)
	if err != nil {
		return err
	}
	defer a.close()
	ctx := cmd.Context()
	rtPath := filepath.Join(a.cfg.DataDir, "instance.json")
	rt, err := server.ReadRuntime(rtPath)
	if err != nil || !server.Alive(ctx, rt) {
		fmt.Fprintln(a.out, "seetok is not running.")
		return nil
	}
	if rt.PID <= 1 || rt.PID == os.Getpid() {
		return fmt.Errorf("invalid PID %d in the runtime file", rt.PID)
	}
	if err := syscall.Kill(rt.PID, syscall.SIGTERM); err != nil {
		return fmt.Errorf("stop PID %d: %w", rt.PID, err)
	}
	deadline := time.Now().Add(StopTimeout)
	for time.Now().Before(deadline) {
		// Gone, or done: the runtime file is removed after the graceful
		// shutdown (an exited child not yet reaped by its parent still has a
		// PID).
		_, rerr := os.Stat(rtPath)
		if err := syscall.Kill(rt.PID, 0); errors.Is(err, syscall.ESRCH) || (errors.Is(rerr, os.ErrNotExist) && !server.Alive(ctx, rt)) {
			fmt.Fprintf(a.out, "seetok stopped (PID %d).\n", rt.PID)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("seetok (PID %d) did not stop within %s", rt.PID, StopTimeout)
}
