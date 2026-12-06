// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package generator_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"html"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/aeciopires/seetok/internal/collectors/all"
	"github.com/aeciopires/seetok/internal/generator"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/privacy"
	"github.com/aeciopires/seetok/internal/testutil"
)

var lastHome string

func export(t *testing.T, names string) (string, *generator.Payload) {
	t.Helper()
	e := testutil.NewEnv(t, testutil.AllSources())
	lastHome = e.Home
	e.Collect(t)
	p, err := generator.Build(t.Context(), e.Catalog, generator.Options{
		ProjectNames: names, Timezone: e.Config.Timezone, TimezoneName: "UTC", WeekStart: e.Config.WeekStart,
		Currency: "USD", Prices: e.Table, Mode: "export",
	})
	testutil.Must(t, err)
	var buf bytes.Buffer
	testutil.Must(t, generator.WriteHTML(&buf, p))
	return buf.String(), p
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// TestCSPHashes recomputes the hashes of the inline script and style.
func TestCSPHashes(t *testing.T) {
	page, _ := export(t, "hash")
	csp := regexp.MustCompile(`http-equiv="Content-Security-Policy" content="([^"]+)"`).FindStringSubmatch(page)
	if csp == nil {
		t.Fatal("no CSP meta")
	}
	policy := html.UnescapeString(csp[1])
	if strings.Contains(policy, "unsafe-inline") || strings.Contains(policy, "unsafe-eval") {
		t.Fatal("unsafe CSP")
	}
	style := regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindStringSubmatch(page)
	scripts := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindAllStringSubmatch(page, -1)
	if style == nil || len(scripts) != 1 {
		t.Fatalf("style %v scripts %d", style != nil, len(scripts))
	}
	if !strings.Contains(policy, "style-src "+sha(style[1])) || !strings.Contains(policy, "script-src "+sha(scripts[0][1])) {
		t.Fatalf("hash mismatch in %s", policy)
	}
	if regexp.MustCompile(`\sstyle="`).MatchString(page) || regexp.MustCompile(`\son[a-z]+="`).MatchString(page) {
		t.Fatal("inline style attribute or event handler")
	}
	head := strings.SplitN(page, `<script id="seetok-data"`, 2)[0]
	for _, bad := range []string{`src="http`, `href="http`, "@import", "url(http"} {
		if strings.Contains(head, bad) {
			t.Errorf("remote reference %q", bad)
		}
	}
}

func TestDefaultExportHasNoPaths(t *testing.T) {
	html, p := export(t, privacy.ModeHash)
	if privacy.LooksLikeAbsPath(html, lastHome) {
		t.Fatal("absolute path or home directory in the default export")
	}
	for _, pr := range p.Dims.Project {
		if !strings.HasPrefix(pr.Name, "project-") && pr.Name != privacy.UnknownProject {
			t.Errorf("project name %q in hash mode", pr.Name)
		}
	}
	hostname, _ := os.Hostname()
	if hostname != "" && len(hostname) > 3 && strings.Contains(html, hostname) {
		t.Error("hostname in export")
	}
	if strings.Contains(html, privacy.CanaryPrefix) {
		t.Fatal("canary leaked into the export")
	}
}

func TestBasenameAndFullModes(t *testing.T) {
	_, p := export(t, privacy.ModeBasename)
	names := map[string]bool{}
	for _, pr := range p.Dims.Project {
		names[pr.Name] = true
	}
	if !names["project-1"] {
		t.Errorf("basename mode: %v", names)
	}
	_, p = export(t, privacy.ModeFull)
	found := false
	for _, pr := range p.Dims.Project {
		found = found || pr.Name == "/home/user/project-1"
	}
	if !found {
		t.Error("full mode")
	}
}

func TestCompressedPayload(t *testing.T) {
	old := generator.CompressAbove
	generator.CompressAbove = 10
	defer func() { generator.CompressAbove = old }()
	page, _ := export(t, "hash")
	if !strings.Contains(html.UnescapeString(page), `data-encoding="gzip+base64url"`) {
		t.Fatal("not compressed")
	}
}

func TestEncodeJSONEscapesScriptClose(t *testing.T) {
	b, _ := generator.EncodeJSON(map[string]string{"x": "</script><script>alert(1)</script>"})
	if strings.Contains(string(b), "</script") || strings.Contains(string(b), "<") {
		t.Fatalf("unescaped: %s", b)
	}
}

func TestEventLevelPayload(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	kol, _ := time.LoadLocation("Asia/Kolkata")
	p, err := generator.Build(t.Context(), e.Catalog, generator.Options{ProjectNames: "hash", Timezone: kol, TimezoneName: "Asia/Kolkata",
		Prices: e.Table, Mode: "export", From: time.Date(2026, 11, 1, 0, 30, 0, 0, kol)})
	testutil.Must(t, err)
	if p.Meta.BucketSeconds != 900 || len(p.Rollups.Rows) == 0 {
		t.Fatalf("bucket %d rows %d", p.Meta.BucketSeconds, len(p.Rollups.Rows))
	}
	var buf bytes.Buffer
	testutil.Must(t, generator.WriteJSON(&buf, p))
	if !strings.Contains(buf.String(), `"bucket_seconds": 900`) {
		t.Fatal("json export")
	}
}

func TestEmptyAndFilteredPayloads(t *testing.T) {
	e := testutil.NewEnv(t, nil)
	p, err := generator.Build(t.Context(), e.Catalog, generator.Options{Mode: "export", ProjectNames: "hash"})
	testutil.Must(t, err)
	if p.Dims.Tool == nil || p.Dims.Project == nil || p.Sessions == nil || p.Sources == nil || len(p.Rollups.Rows) != 0 {
		t.Fatal("empty payload must have empty arrays, not nulls")
	}
	e2 := testutil.NewEnv(t, testutil.AllSources())
	e2.Collect(t)
	p, err = generator.Build(t.Context(), e2.Catalog, generator.Options{Mode: "export", ProjectNames: "hash", Tools: []string{"cursor"},
		Prices: e2.Table, PriceStatus: pricing.Status{Version: "v", LastError: "x"}})
	testutil.Must(t, err)
	for _, s := range p.Sources {
		if s.Tool != "cursor" {
			t.Errorf("source of %s in a cursor-only payload", s.Tool)
		}
	}
	if p.Prices.Published.LastError != "x" {
		t.Error("price status")
	}
}

func FuzzEncodeJSON(f *testing.F) {
	f.Add("</script><!--")
	f.Fuzz(func(t *testing.T, s string) {
		b, err := generator.EncodeJSON(map[string]string{"x": s})
		if err != nil {
			return
		}
		if strings.Contains(string(b), "<") || strings.Contains(string(b), ">") {
			t.Fatalf("unescaped: %s", b)
		}
	})
}

// TestAnonymizedExport checks that --anonymize removes every identifier that
// links an export to a machine, a project or a tool's files, and changes no
// number.
func TestAnonymizedExport(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	o := generator.Options{ProjectNames: "full", Timezone: e.Config.Timezone, TimezoneName: "UTC", WeekStart: e.Config.WeekStart,
		Currency: "USD", Prices: e.Table, Mode: "export", Now: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}
	first, err := generator.Build(t.Context(), e.Catalog, o)
	testutil.Must(t, err)
	var path string
	for _, p := range first.Dims.Project {
		if strings.HasPrefix(p.Name, "/") {
			path = p.Name
			break
		}
	}
	if path == "" {
		t.Fatal("no project path in the fixture")
	}
	o.Aliases = map[string]string{path: "ALIAS_THAT_MUST_GO"}
	plain, err := generator.Build(t.Context(), e.Catalog, o)
	testutil.Must(t, err)
	o.Anonymize = true
	anon, err := generator.Build(t.Context(), e.Catalog, o)
	testutil.Must(t, err)

	// Same numbers.
	if !reflect.DeepEqual(plain.Rollups, anon.Rollups) || !reflect.DeepEqual(plain.Meta.Totals, anon.Meta.Totals) ||
		len(plain.Sessions) != len(anon.Sessions) || len(plain.Sources) != len(anon.Sources) || len(plain.Sessions) == 0 {
		t.Fatal("anonymizing changed the data")
	}
	if !anon.Meta.Anonymized || anon.Meta.ProjectNames != generator.ProjectNamesAnonymized {
		t.Errorf("meta %+v", anon.Meta)
	}
	var buf bytes.Buffer
	testutil.Must(t, generator.WriteJSON(&buf, anon))
	out := buf.String()
	var leaks []string
	for _, s := range plain.Sessions {
		_, native, _ := strings.Cut(s.ID, ":")
		leaks = append(leaks, s.ID, native)
	}
	for _, p := range plain.Dims.Project {
		if p.ID != "unknown" {
			leaks = append(leaks, p.ID, p.Name)
		}
	}
	for _, s := range plain.Sources {
		leaks = append(leaks, s.ID)
	}
	leaks = append(leaks, "ALIAS_THAT_MUST_GO", e.Home)
	for _, l := range leaks {
		if l != "" && strings.Contains(out, l) {
			t.Errorf("anonymized export contains %q", l)
		}
	}
	// Message ids never reach a payload, anonymized or not.
	for _, id := range []string{"msg_1", "msg_24a6231e30019YszCbXVMTfvXx", "req_"} {
		if strings.Contains(out, id) {
			t.Errorf("message id %q in the export", id)
		}
	}
	// References stay consistent and the numbering follows start times.
	projects := map[string]bool{"unknown": true}
	for _, p := range anon.Dims.Project {
		projects[p.ID] = true
		if p.ID != "unknown" && (p.Name != p.ID || !strings.HasPrefix(p.ID, "project-")) {
			t.Errorf("project %+v", p)
		}
	}
	seen := map[string]bool{}
	for _, s := range anon.Sessions {
		if !strings.HasPrefix(s.ID, "session-") || seen[s.ID] || !projects[s.ProjectID] {
			t.Errorf("session %s project %s", s.ID, s.ProjectID)
		}
		seen[s.ID] = true
	}
	for i, s := range anon.Sources {
		if s.ID != "source-"+strconv.Itoa(i+1) || s.PathHint != "" {
			t.Errorf("source %+v", s)
		}
	}
	again, err := generator.Build(t.Context(), e.Catalog, o)
	testutil.Must(t, err)
	if !reflect.DeepEqual(again, anon) {
		t.Error("anonymization is not deterministic")
	}
}
