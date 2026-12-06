// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

package fetch

import (
	"regexp"
	"strings"
)

// Helpers shared by the fetcher bricks to read Markdown pricing pages.

// MDTable is one pipe table: header cells and rows.
type MDTable struct {
	Header []string
	Rows   [][]string
}

// Section returns the text after the first heading line that starts with
// heading (e.g. "## Model pricing") up to the next heading of the same or a
// higher level. ok is false when the heading is absent.
func Section(doc, heading string) (string, bool) {
	level := len(heading) - len(strings.TrimLeft(heading, "#"))
	lines := strings.Split(doc, "\n")
	start := -1
	for i, l := range lines {
		if start < 0 {
			if strings.HasPrefix(strings.TrimSpace(l), heading) {
				start = i + 1
			}
			continue
		}
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") {
			lv := len(t) - len(strings.TrimLeft(t, "#"))
			if lv <= level && strings.HasPrefix(t[lv:], " ") {
				return strings.Join(lines[start:i], "\n"), true
			}
		}
	}
	if start < 0 {
		return "", false
	}
	return strings.Join(lines[start:], "\n"), true
}

// Tables extracts every pipe table of a Markdown fragment.
func Tables(md string) []MDTable {
	var out []MDTable
	var cur *MDTable
	for l := range strings.SplitSeq(md, "\n") {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "|") {
			if cur != nil {
				out = append(out, *cur)
				cur = nil
			}
			continue
		}
		cells := splitRow(t)
		switch {
		case cur == nil:
			cur = &MDTable{Header: cells}
		case isSeparator(cells):
		default:
			cur.Rows = append(cur.Rows, cells)
		}
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

func splitRow(t string) []string {
	t = strings.TrimSuffix(strings.TrimPrefix(t, "|"), "|")
	parts := strings.Split(t, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

var sepRe = regexp.MustCompile(`^:?-{3,}:?$`)

func isSeparator(cells []string) bool {
	for _, c := range cells {
		if !sepRe.MatchString(c) {
			return false
		}
	}
	return len(cells) > 0
}

var (
	supRe  = regexp.MustCompile(`<sup>.*?</sup>`)
	linkRe = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	tagRe  = regexp.MustCompile(`<[^>]+>`)
	// MoneyRe matches "$1.50", "$0.125".
	MoneyRe = regexp.MustCompile(`\$\s?([0-9]+(?:\.[0-9]+)?)`)
)

// CleanCell removes footnotes, links (keeping text) and HTML tags.
func CleanCell(s string) string {
	s = supRe.ReplaceAllString(s, "")
	s = linkRe.ReplaceAllString(s, "$1")
	s = tagRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "**", "")
	return strings.TrimSpace(s)
}

// Money returns the first dollar amount of a cell ("" when none, e.g. "-").
func Money(s string) string {
	m := MoneyRe.FindStringSubmatch(CleanCell(s))
	if m == nil {
		return ""
	}
	return m[1]
}
