// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package web embeds the dashboard UI (plan 7.12): web/dist/app.js, bundled by
// esbuild from the TypeScript sources in web/src (committed, so go build and
// go install need no Node or esbuild), Material 3 tokens and components in
// web/css, and seetok's own SVG icons. Nothing is loaded from the network.
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"io/fs"
	"strings"
	"sync"
)

//go:embed dist/app.js css/*.css icon.svg favicon.svg
var files embed.FS

var build = sync.OnceValues(func() (string, string) {
	js, err := files.ReadFile("dist/app.js")
	if err != nil {
		panic(err)
	}
	var css strings.Builder
	entries, _ := fs.ReadDir(files, "css")
	for _, e := range entries {
		b, _ := files.ReadFile("css/" + e.Name())
		css.Write(b)
		css.WriteString("\n")
	}
	return strings.TrimRight(string(js), "\n"), css.String()
})

// AppJS returns the bundled application script.
func AppJS() string { js, _ := build(); return js }

// AppCSS returns the concatenated stylesheet.
func AppCSS() string { _, css := build(); return css }

// Icon returns the adaptive logo.
func Icon() []byte { b, _ := files.ReadFile("icon.svg"); return b }

// Favicon returns the simplified 16/32 px favicon.
func Favicon() []byte { b, _ := files.ReadFile("favicon.svg"); return b }

// IconDataURL returns the favicon as a data: URL (export).
func IconDataURL() string {
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(Favicon())
}

// AssetHash identifies the current assets (cache busting, immutable caching).
func AssetHash() string {
	h := sha256.New()
	h.Write([]byte(AppJS()))
	h.Write([]byte(AppCSS()))
	return hex.EncodeToString(h.Sum(nil))[:12]
}
