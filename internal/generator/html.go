// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package generator

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"html/template"
	"io"

	"github.com/aeciopires/seetok/web"
)

// CompressAbove is the payload size above which the export embeds the data
// gzip-compressed and base64url-encoded (decoded with DecompressionStream).
var CompressAbove = 2 << 20

const page = `<!doctype html>
<html lang="en" data-theme="dark">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Inline}}<meta http-equiv="Content-Security-Policy" content="{{.CSP}}">{{end}}
<meta name="referrer" content="no-referrer">
<meta name="color-scheme" content="dark light">
<title>{{.Title}}</title>
<link rel="icon" type="image/svg+xml" href="{{.Icon}}">
{{if .Inline}}<style>{{.CSS}}</style>{{else}}<link rel="stylesheet" href="/app/app.css?v={{.AssetHash}}">{{end}}
</head>
<body>
<noscript><p class="noscript">seetok needs JavaScript to draw the dashboard. No data leaves this page.</p></noscript>
<div id="app" aria-live="polite"></div>
{{if .Inline}}<script id="seetok-data" type="application/json" data-encoding="{{.Encoding}}">{{.Data}}</script>
<script>{{.JS}}</script>{{else}}<script src="/app/app.js?v={{.AssetHash}}"></script>{{end}}
</body>
</html>
`

var tmpl = template.Must(template.New("page").Parse(page))

type pageData struct {
	Inline    bool
	Title     string
	CSP       string
	CSS       template.CSS
	JS        template.JS
	Data      template.JS
	Encoding  string
	Icon      template.URL
	AssetHash string
}

// EncodeJSON marshals with HTML-safe escaping (<, >, & as \u00XX) so the data
// can never close its <script> element.
func EncodeJSON(v any) ([]byte, error) {
	return json.Marshal(v, jsontext.EscapeForHTML(true), json.Deterministic(true))
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// ExportCSP builds the export's Content-Security-Policy for the inline script
// and style (no 'unsafe-inline').
func ExportCSP(js, css string) string {
	return "default-src 'none'; script-src " + hash(js) + "; style-src " + hash(css) +
		"; img-src data:; connect-src 'none'; base-uri 'none'; form-action 'none'"
}

// WriteHTML renders the self-contained offline dashboard.
func WriteHTML(w io.Writer, p *Payload) error {
	data, err := EncodeJSON(p)
	if err != nil {
		return err
	}
	enc := "json"
	if len(data) > CompressAbove {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if _, err := zw.Write(data); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		data = []byte(base64.RawURLEncoding.EncodeToString(buf.Bytes()))
		enc = "gzip+base64url"
	}
	js, css := web.AppJS(), web.AppCSS()
	// The CSS and JS are our own embedded assets and data is JSON encoded with
	// HTML escaping (<, >, & as \u00XX), so it cannot close its element.
	return tmpl.Execute(w, pageData{
		Inline: true, Title: p.Meta.Title, CSP: ExportCSP(js, css),
		CSS:      template.CSS(css), //nolint:gosec // G203: our own embedded stylesheet
		JS:       template.JS(js),   //nolint:gosec // G203: our own embedded script
		Data:     template.JS(data), //nolint:gosec // G203: HTML-escaped JSON
		Encoding: enc,
		Icon:     template.URL(web.IconDataURL()), //nolint:gosec // G203: our own favicon as a data URL
	})
}

// WriteJSON writes the aggregated payload as JSON (export --format json).
func WriteJSON(w io.Writer, p *Payload) error {
	data, err := json.Marshal(p, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// ServedPage renders the server's index.html (external assets only, so the
// server CSP needs no inline hashes).
func ServedPage(title string) ([]byte, error) {
	var buf bytes.Buffer
	err := tmpl.Execute(&buf, pageData{Title: title, Icon: template.URL("/app/icon.svg"), AssetHash: web.AssetHash()})
	return buf.Bytes(), err
}
