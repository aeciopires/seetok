// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package sourcefs is the read-only access layer to AI tool files: O_RDONLY
// opens confined to a source root, stat checkpoints and a JSONL line reader.
// Nothing in this package ever writes, chmods, locks or renames a file.
package sourcefs

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// MaxLine is the largest JSONL line decoded (plan 7.2).
var MaxLine = 64 << 20

// HeadSize is the size of the prefix hashed to detect rewrites.
const HeadSize = 4096

// ErrOutsideRoot is returned when a path resolves outside its source root.
var ErrOutsideRoot = errors.New("path escapes the source root")

// ErrNotRegular is returned for anything that is not a regular file.
var ErrNotRegular = errors.New("not a regular file")

var (
	obsMu    sync.Mutex
	observer func(path string)
)

// SetOpenObserver installs a hook called with every path opened through this
// package (tests assert never-opened files). It returns a restore function.
func SetOpenObserver(fn func(path string)) func() {
	obsMu.Lock()
	prev := observer
	observer = fn
	obsMu.Unlock()
	return func() {
		obsMu.Lock()
		observer = prev
		obsMu.Unlock()
	}
}

// notify calls the observer under the lock, so test hooks need no locking
// even with parallel parse workers.
func notify(p string) {
	obsMu.Lock()
	defer obsMu.Unlock()
	if observer != nil {
		observer(p)
	}
}

// Resolve resolves symlinks of p once and checks that the target stays under
// root (also resolved). It returns the resolved path.
func Resolve(root, p string) (string, error) {
	rr, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	rp, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if rp != rr && !strings.HasPrefix(rp, rr+string(filepath.Separator)) {
		return "", ErrOutsideRoot
	}
	return rp, nil
}

// Open opens a regular file read-only (O_RDONLY|O_NONBLOCK so a FIFO never
// blocks) and rejects anything else after open.
func Open(p string) (*os.File, os.FileInfo, error) {
	notify(p)
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, fmt.Errorf("%w: %s", ErrNotRegular, st.Mode().Type())
	}
	return f, st, nil
}

// ReadFile reads a whole small regular file read-only with a size cap.
func ReadFile(p string, max int64) ([]byte, error) {
	f, st, err := Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.Size() > max {
		return nil, fmt.Errorf("file larger than %d bytes", max)
	}
	return io.ReadAll(io.LimitReader(f, max))
}

// FileID returns the device and inode of a file info.
func FileID(st os.FileInfo) (dev, ino uint64) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(s.Dev), uint64(s.Ino) //nolint:unconvert // Dev is int32 on darwin
	}
	return 0, 0
}

// Stat describes a file without opening it.
type Stat struct {
	Device, Inode uint64
	Size          int64
	ModTime       time.Time
}

// StatPath stats a path (following symlinks).
func StatPath(p string) (Stat, error) {
	st, err := os.Stat(p)
	if err != nil {
		return Stat{}, err
	}
	d, i := FileID(st)
	return Stat{Device: d, Inode: i, Size: st.Size(), ModTime: st.ModTime().UTC()}, nil
}

// HeadHash hashes the first min(HeadSize, size) bytes from an open file.
// To compare with a checkpoint, pass the checkpoint's size: a file that only
// grew keeps the same prefix hash.
func HeadHash(f *os.File, size int64) (string, error) {
	n := max(0, min(int64(HeadSize), size))
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, 0); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:]), nil
}

// Line is one complete JSONL line.
type Line struct {
	Offset  int64  // byte offset of the line start
	Data    []byte // without the trailing newline; valid until the next iteration
	TooLong bool   // the line exceeded MaxLine and was skipped (Data is nil)
}

// JSONL reads complete lines of an open file starting at offset. After the
// iteration, End() is the offset after the last complete line: a final line
// without "\n" is not consumed (a tool may still be writing it).
type JSONL struct {
	f     *os.File
	start int64
	end   int64
	read  int64
	err   error
}

// NewJSONL prepares a reader at offset.
func NewJSONL(f *os.File, offset int64) *JSONL { return &JSONL{f: f, start: offset, end: offset} }

// End is the offset after the last complete line read.
func (j *JSONL) End() int64 { return j.end }

// BytesRead is the number of bytes consumed.
func (j *JSONL) BytesRead() int64 { return j.read }

// Err is the I/O error that stopped the iteration, if any.
func (j *JSONL) Err() error { return j.err }

// Lines iterates over complete lines.
func (j *JSONL) Lines() iter.Seq[Line] {
	return func(yield func(Line) bool) {
		if _, err := j.f.Seek(j.start, io.SeekStart); err != nil {
			j.err = err
			return
		}
		r := bufio.NewReaderSize(j.f, 256<<10)
		off := j.start
		var buf []byte
		for {
			chunk, err := r.ReadSlice('\n')
			switch {
			case err == nil:
				data := chunk
				if len(buf) > 0 {
					buf = append(buf, chunk...)
					data = buf
				}
				l := Line{Offset: off}
				if len(data) > MaxLine {
					l.TooLong = true
				} else {
					l.Data = bytes.TrimRight(data, "\r\n")
				}
				off += int64(len(data))
				j.end, j.read = off, off-j.start
				buf = buf[:0]
				if !yield(l) {
					return
				}
			case errors.Is(err, bufio.ErrBufferFull):
				if len(buf)+len(chunk) > MaxLine {
					// Skip to the next newline without keeping data.
					skipped := int64(len(buf)) + int64(len(chunk))
					buf = buf[:0]
					for {
						c, err := r.ReadSlice('\n')
						skipped += int64(len(c))
						if err == nil {
							break
						}
						if !errors.Is(err, bufio.ErrBufferFull) {
							if !errors.Is(err, io.EOF) {
								j.err = err
							}
							return // incomplete final line: not consumed
						}
					}
					l := Line{Offset: off, TooLong: true}
					off += skipped
					j.end, j.read = off, off-j.start
					if !yield(l) {
						return
					}
					continue
				}
				buf = append(buf, chunk...)
			case errors.Is(err, io.EOF):
				return // partial final line (or nothing) left unconsumed
			default:
				j.err = err
				return
			}
		}
	}
}
