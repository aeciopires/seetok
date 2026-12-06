// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package sourcefs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func readAll(t *testing.T, p string, off int64) ([]string, int64, int) {
	t.Helper()
	f, _, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := NewJSONL(f, off)
	var lines []string
	tooLong := 0
	for l := range r.Lines() {
		if l.TooLong {
			tooLong++
			continue
		}
		lines = append(lines, string(l.Data))
	}
	return lines, r.End(), tooLong
}

func TestJSONLPartialLastLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jsonl")
	os.WriteFile(p, []byte("one\ntwo\r\nthr"), 0o644)
	lines, end, _ := readAll(t, p, 0)
	if strings.Join(lines, "|") != "one|two" || end != 9 {
		t.Fatalf("lines %q end %d", lines, end)
	}
	// Resuming from the checkpoint reads the completed line only.
	os.WriteFile(p, []byte("one\ntwo\r\nthree\n"), 0o644)
	lines, end, _ = readAll(t, p, end)
	if strings.Join(lines, "|") != "three" || end != 15 {
		t.Fatalf("resume: %q end %d", lines, end)
	}
}

func TestJSONLTooLong(t *testing.T) {
	old := MaxLine
	MaxLine = 1000
	defer func() { MaxLine = old }()
	p := filepath.Join(t.TempDir(), "a.jsonl")
	body := "a\n" + strings.Repeat("x", 600_000) + "\nb\n" + strings.Repeat("y", 1500) + "\nc\n"
	os.WriteFile(p, []byte(body), 0o644)
	lines, end, tooLong := readAll(t, p, 0)
	if strings.Join(lines, "|") != "a|b|c" || tooLong != 2 || end != int64(len(body)) {
		t.Fatalf("lines %q tooLong %d end %d/%d", lines, tooLong, end, len(body))
	}
	// A too-long final line without newline is not consumed.
	os.WriteFile(p, []byte("a\n"+strings.Repeat("z", 600_000)), 0o644)
	lines, end, _ = readAll(t, p, 0)
	if len(lines) != 1 || end != 2 {
		t.Fatalf("partial too-long: %d lines end %d", len(lines), end)
	}
}

func TestOpenRejectsNonRegular(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Open(dir); !errors.Is(err, ErrNotRegular) {
		t.Errorf("dir: %v", err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err == nil {
		if _, _, err := Open(fifo); !errors.Is(err, ErrNotRegular) {
			t.Errorf("fifo: %v", err)
		}
	}
}

func TestResolveConfinesSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.jsonl")
	os.WriteFile(outside, []byte("x\n"), 0o644)
	link := filepath.Join(root, "link.jsonl")
	os.Symlink(outside, link)
	if _, err := Resolve(root, link); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("symlink escape: %v", err)
	}
	inside := filepath.Join(root, "in.jsonl")
	os.WriteFile(inside, []byte("x\n"), 0o644)
	if _, err := Resolve(root, inside); err != nil {
		t.Fatal(err)
	}
}

func TestHeadHashPrefix(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a")
	os.WriteFile(p, []byte("hello"), 0o644)
	f, st, _ := Open(p)
	h1, _ := HeadHash(f, st.Size())
	f.Close()
	os.WriteFile(p, []byte("hello world"), 0o644)
	f, _, _ = Open(p)
	defer f.Close()
	h2, _ := HeadHash(f, 5)
	if h1 != h2 {
		t.Fatal("prefix hash changed after an append")
	}
}

func TestOpenObserver(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a")
	os.WriteFile(p, nil, 0o644)
	var seen []string
	restore := SetOpenObserver(func(s string) { seen = append(seen, s) })
	f, _, _ := Open(p)
	f.Close()
	restore()
	if len(seen) != 1 || seen[0] != p {
		t.Fatal(seen)
	}
}

func BenchmarkJSONLLines(b *testing.B) {
	p := filepath.Join(b.TempDir(), "a.jsonl")
	os.WriteFile(p, []byte(strings.Repeat(`{"type":"assistant","message":{"usage":{"input_tokens":1}}}`+"\n", 20000)), 0o644)
	b.ReportAllocs()
	for b.Loop() {
		f, _, _ := Open(p)
		r := NewJSONL(f, 0)
		for range r.Lines() {
		}
		f.Close()
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := Resolve(filepath.Join(dir, "missing"), dir); err == nil {
		t.Error("missing root")
	}
	if _, err := Resolve(dir, filepath.Join(dir, "missing")); err == nil {
		t.Error("missing path")
	}
	p := filepath.Join(dir, "big")
	os.WriteFile(p, []byte(strings.Repeat("x", 100)), 0o644)
	if _, err := ReadFile(p, 10); err == nil {
		t.Error("size cap")
	}
	if b, err := ReadFile(p, 1000); err != nil || len(b) != 100 {
		t.Error(err)
	}
	if _, err := ReadFile(filepath.Join(dir, "none"), 10); err == nil {
		t.Error("missing file")
	}
	if _, err := StatPath(filepath.Join(dir, "none")); err == nil {
		t.Error("stat missing")
	}
	if _, _, err := Open(filepath.Join(dir, "none")); err == nil {
		t.Error("open missing")
	}
}

// FuzzJSONL: any content and any truncation point yields only complete lines,
// and the end offset never passes a partial line.
func FuzzJSONL(f *testing.F) {
	f.Add([]byte("a\nb\nc"), 3)
	f.Add([]byte("\n\n\r\n"), 0)
	f.Fuzz(func(t *testing.T, data []byte, cut int) {
		if cut < 0 || cut > len(data) {
			cut = len(data)
		}
		p := filepath.Join(t.TempDir(), "f")
		os.WriteFile(p, data[:cut], 0o644)
		fh, _, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		r := NewJSONL(fh, 0)
		var n int64
		for l := range r.Lines() {
			n += int64(len(l.Data))
		}
		end := r.End()
		if end > int64(cut) || (end > 0 && data[end-1] != '\n') {
			t.Fatalf("end %d of %d", end, cut)
		}
	})
}
