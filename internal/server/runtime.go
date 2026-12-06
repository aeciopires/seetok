// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package server

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"net/http"
	"os"
	"time"
)

// Runtime is the content of <data dir>/instance.json (0600): it lets a second
// `seetok` find the running instance and print its URL (decision D2).
type Runtime struct {
	PID       int       `json:"pid"`
	URL       string    `json:"url"`   // without the token
	Token     string    `json:"token"` // 0600 file in the 0700 data dir
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
}

// WriteRuntime writes the runtime file.
func WriteRuntime(path string, rt Runtime) error {
	data, err := json.Marshal(rt)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RemoveRuntime deletes the runtime file if it still belongs to this process.
func RemoveRuntime(path string) {
	if rt, err := ReadRuntime(path); err == nil && rt.PID == os.Getpid() {
		_ = os.Remove(path)
	}
}

// ReadRuntime reads the runtime file.
func ReadRuntime(path string) (Runtime, error) {
	var rt Runtime
	data, err := os.ReadFile(path)
	if err != nil {
		return rt, err
	}
	err = json.Unmarshal(data, &rt)
	return rt, err
}

// Alive checks a running instance with GET /api/v1/version (1 s timeout).
// This request goes to the local seetok itself, never to the network.
func Alive(ctx context.Context, rt Runtime) bool {
	if rt.URL == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rt.URL+"api/v1/version", nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-Seetok-Token", rt.Token)
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var v struct {
		Version string `json:"version"`
	}
	return resp.StatusCode == 200 && json.UnmarshalRead(resp.Body, &v) == nil && v.Version != ""
}

// ErrNoInstance means no live instance was found.
var ErrNoInstance = errors.New("no running instance")
