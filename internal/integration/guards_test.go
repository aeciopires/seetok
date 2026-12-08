// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package integration

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aeciopires/seetok/internal/testutil"
)

var harnessIDs = []string{"claude-code", "claude", "opencode", "cursor"}

// brickDirs may name their own harness.
var brickDirs = []string{"internal/collectors/claude", "internal/collectors/opencode", "internal/collectors/cursor",
	"internal/collectors/example", "internal/collectors/all"}

// TestNoHarnessNamesInCore: no package outside a brick imports a brick or
// contains a string literal equal to a harness id; the core UI never names one.
func TestNoHarnessNamesInCore(t *testing.T) {
	root := testutil.Root()
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if slices.ContainsFunc(brickDirs, func(b string) bool { return strings.HasPrefix(rel, b+"/") }) ||
			strings.HasPrefix(rel, "internal/testutil/") || strings.HasPrefix(rel, "internal/integration/") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			for _, b := range brickDirs[:4] {
				if path == "github.com/aeciopires/seetok/"+b {
					t.Errorf("%s imports brick %s", rel, b)
				}
			}
		}
		full, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(full, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				v, _ := strconv.Unquote(lit.Value)
				if slices.Contains(harnessIDs, v) {
					t.Errorf("%s: harness name %q in the core", rel, v)
				}
			}
			return true
		})
		return nil
	})
	testutil.Must(t, err)
	// The core UI (web/src outside web/src/bricks, and the views) never names a harness.
	quoted := regexp.MustCompile(`["'](claude-code|claude|opencode|cursor)["']`)
	for _, dir := range []string{"web/src", "web/src/widgets", "web/views"} {
		entries, _ := os.ReadDir(filepath.Join(root, dir))
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			data, _ := os.ReadFile(filepath.Join(root, dir, e.Name()))
			if m := quoted.Find(data); m != nil {
				t.Errorf("%s/%s names a harness: %s", dir, e.Name(), m)
			}
		}
	}
}

// TestSPDXHeaders: every Go file starts with the SPDX identifier.
func TestSPDXHeaders(t *testing.T) {
	root := testutil.Root()
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if strings.HasSuffix(p, ".go") {
			data, _ := os.ReadFile(p)
			if !strings.HasPrefix(string(data), "// SPDX-License-Identifier: GPL-3.0-only\n") {
				t.Errorf("%s: missing SPDX header", p)
			}
		}
		return nil
	})
}

// TestReleaseBinaryDeps: dev-only code (price fetchers, HTML parsing, the UI
// bundler, test helpers) is never linked into the release binary, nor
// Sigstore's Go libraries (seetok update verifies bundles with the standard
// library, plan D21).
func TestReleaseBinaryDeps(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/aeciopires/seetok/cmd/seetok").Output()
	if err != nil {
		t.Skip("go list unavailable:", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, bad := range []string{"/tools/", "/testutil", "golang.org/x/net/html", "evanw/esbuild", "go.opentelemetry.io", "github.com/sigstore/"} {
			if strings.Contains(dep, bad) {
				t.Errorf("release binary links %s", dep)
			}
		}
	}
}
