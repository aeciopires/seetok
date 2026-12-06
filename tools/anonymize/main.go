// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Command anonymize turns a real source file into a test fixture (plan 7.2):
// JSONL transcripts, single JSON files and SQLite databases (every TEXT/BLOB
// column that holds JSON). It keeps the structure and every number, keeps
// allow-listed enum values (model ids, types, tiers), replaces every other
// string with SEETOK_CANARY_<n>, re-maps ids consistently (same input id, same
// fake id), shifts timestamps by a fixed offset and rewrites paths to
// /home/user/project-<n>. Review the output by hand before committing it and
// run `make fixtures-check`. Dev-only: never part of the release binary.
package main

import (
	"bufio"
	"database/sql"
	json "encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// keep lists keys whose string values are structural, not content.
var keep = map[string]bool{
	"type": true, "role": true, "model": true, "modelID": true, "providerID": true, "modelName": true, "modelId": true,
	"service_tier": true, "speed": true, "inference_geo": true, "version": true, "unifiedMode": true,
}

// ids are re-mapped consistently.
var idKeys = regexp.MustCompile(`(?i)^(id|uuid|parentUuid|sessionId|sessionID|session_id|requestId|messageId|composerId|bubbleId|leafUuid)$`)

type anon struct {
	canary int
	ids    map[string]string
	paths  map[string]string
	shift  time.Duration
}

func (a *anon) next() string { a.canary++; return fmt.Sprintf("SEETOK_CANARY_%d", a.canary) }

func (a *anon) id(v string) string {
	if v == "" {
		return v
	}
	if m, ok := a.ids[v]; ok {
		return m
	}
	m := fmt.Sprintf("id-%06d", len(a.ids)+1)
	a.ids[v] = m
	return m
}

func (a *anon) path(v string) string {
	if m, ok := a.paths[v]; ok {
		return m
	}
	m := fmt.Sprintf("/home/user/project-%d", len(a.paths)+1)
	a.paths[v] = m
	return m
}

func (a *anon) time(v string) (string, bool) {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return "", false
	}
	return t.Add(a.shift).UTC().Format(time.RFC3339Nano), true
}

func (a *anon) walk(key string, v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = a.walk(k, val)
		}
		return x
	case []any:
		for i := range x {
			x[i] = a.walk(key, x[i])
		}
		return x
	case string:
		switch {
		case keep[key]:
			return x
		case idKeys.MatchString(key):
			return a.id(x)
		case key == "cwd" || key == "root" || key == "folder":
			return a.path(x)
		}
		if t, ok := a.time(x); ok {
			return t
		}
		return a.next()
	case float64:
		if (key == "created" || key == "completed" || key == "createdAt" || key == "lastUpdatedAt" || key == "time_created") && x > 1e12 {
			return x + float64(a.shift.Milliseconds())
		}
		return x
	}
	return v
}

func (a *anon) json(data []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return json.Marshal(a.walk("", v))
}

func main() {
	in := flag.String("in", "", "source file (.jsonl, .json, .db, .vscdb)")
	out := flag.String("out", "", "fixture file to write")
	shift := flag.Duration("shift", -24*time.Hour*365, "timestamp shift")
	flag.Parse()
	if *in == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: anonymize -in <source> -out <fixture>")
		os.Exit(2)
	}
	a := &anon{ids: map[string]string{}, paths: map[string]string{}, shift: *shift}
	var err error
	switch filepath.Ext(*in) {
	case ".jsonl":
		err = jsonl(a, *in, *out)
	case ".json":
		var data []byte
		if data, err = os.ReadFile(*in); err == nil {
			if data, err = a.json(data); err == nil {
				err = os.WriteFile(*out, data, 0o644)
			}
		}
	case ".db", ".vscdb":
		err = sqlite(a, *in, *out)
	default:
		err = fmt.Errorf("unsupported file type %s", filepath.Ext(*in))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "anonymize:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "wrote %s: %d strings replaced, %d ids, %d paths. Review it before committing.\n", *out, a.canary, len(a.ids), len(a.paths))
}

func jsonl(a *anon, in, out string) error {
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := os.Create(out)
	if err != nil {
		return err
	}
	defer w.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line, err := a.json(sc.Bytes())
		if err != nil {
			continue // malformed lines are dropped; write broken fixtures by hand
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	return sc.Err()
}

// sqlite copies the schema and rows, anonymizing every JSON value and every
// other text value except keys of key/value tables.
func sqlite(a *anon, in, out string) error {
	src, err := sql.Open("sqlite", "file:"+in+"?mode=ro")
	if err != nil {
		return err
	}
	defer src.Close()
	os.Remove(out)
	dst, err := sql.Open("sqlite", "file:"+out)
	if err != nil {
		return err
	}
	defer dst.Close()
	rows, err := src.Query("SELECT name, sql FROM sqlite_master WHERE type='table' AND sql IS NOT NULL")
	if err != nil {
		return err
	}
	type table struct{ name, ddl string }
	var tables []table
	for rows.Next() {
		var t table
		if err := rows.Scan(&t.name, &t.ddl); err != nil {
			return err
		}
		if !strings.HasPrefix(t.name, "sqlite_") {
			tables = append(tables, t)
		}
	}
	rows.Close()
	for _, t := range tables {
		if _, err := dst.Exec(t.ddl); err != nil {
			return err
		}
		r, err := src.Query(`SELECT * FROM "` + t.name + `"`)
		if err != nil {
			return err
		}
		cols, _ := r.Columns()
		ph := strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")
		for r.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := r.Scan(ptrs...); err != nil {
				return err
			}
			for i, v := range vals {
				var s string
				switch x := v.(type) {
				case string:
					s = x
				case []byte:
					s = string(x)
				default:
					continue
				}
				if cols[i] == "key" {
					vals[i] = anonKey(a, s)
				} else if b, err := a.json([]byte(s)); err == nil {
					vals[i] = string(b)
				} else if idKeys.MatchString(cols[i]) || strings.HasSuffix(cols[i], "Id") || strings.HasSuffix(cols[i], "_id") {
					vals[i] = a.id(s)
				} else if cols[i] != "type" {
					vals[i] = a.next()
				}
			}
			if _, err := dst.Exec(`INSERT INTO "`+t.name+`" VALUES(`+ph+`)`, vals...); err != nil {
				return err
			}
		}
		r.Close()
	}
	return nil
}

// anonKey keeps the prefix of kv keys ("bubbleId:<a>:<b>") and maps the ids.
func anonKey(a *anon, k string) string {
	parts := strings.Split(k, ":")
	for i := 1; i < len(parts); i++ {
		parts[i] = a.id(parts[i])
	}
	return strings.Join(parts, ":")
}
