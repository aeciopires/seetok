// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package opencode is the OpenCode collector brick (plan 7.4): SQLite
// opencode.db (tables message and session_message, detected by schema
// introspection) and the legacy JSON tree storage/message/<session>/msg_*.json.
// The session_message layout was verified against a real OpenCode 2.4.5
// install (docs/collectors/opencode.md).
package opencode

import (
	"cmp"
	"context"
	json "encoding/json/v2"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/sourcefs"
	"github.com/aeciopires/seetok/internal/sqlitesrc"
)

// ID is the stable tool id.
const ID = "opencode"

// Allowed SQL statements (plan 7.6 rule 7).
const (
	qMessage = "SELECT id, session_id, data FROM message"
	// qSessionMessage reads the message id from the id column: OpenCode 2.4.5
	// writes neither id nor role inside data (observed on a real install).
	qSessionMessage = "SELECT id, session_id, data FROM session_message WHERE type = 'assistant'"
	// qSessionMessageNoID is the fallback for layouts without an id column.
	qSessionMessageNoID = "SELECT rowid, session_id, data FROM session_message WHERE type = 'assistant'"
	// qSessionProject maps sessions to their project when data has no path
	// (OpenCode 2.4.5). Only ids and paths are selected, never the title.
	qSessionProject = "SELECT s.id, s.directory, p.worktree FROM session_v2 s LEFT JOIN project p ON p.id = s.project_id"
	// qSessionDir is the fallback when the project table is absent.
	qSessionDir = "SELECT id, directory, NULL FROM session_v2"
)

// Statements is the full allow-list (tests assert the executed set).
var Statements = []string{qMessage, qSessionMessage, qSessionMessageNoID, qSessionProject, qSessionDir}

// Collector implements collectors.Collector.
type Collector struct{}

func init() { registry.Register(&Collector{}) }

// Descriptor implements collectors.Collector.
func (c *Collector) Descriptor() collectors.Descriptor {
	return collectors.Descriptor{
		ID: ID, Order: 20, Short: "opencode", DisplayName: "OpenCode", Vendor: "OpenCode",
		IconSVG:     "M7 5 2 12l5 7M17 5l5 7-5 7M14 4l-4 16",
		DocsURL:     "https://github.com/aeciopires/seetok/blob/main/docs/collectors/opencode.md",
		UpstreamURL: "https://opencode.ai/docs/",
		DefaultPaths: map[string][]string{
			"linux":  {"$OPENCODE_DB", "$OPENCODE_DATA_DIR", "$XDG_DATA_HOME/opencode", "~/.local/share/opencode"},
			"darwin": {"$OPENCODE_DB", "$OPENCODE_DATA_DIR", "$XDG_DATA_HOME/opencode", "~/.local/share/opencode", "~/Library/Application Support/opencode"},
		},
		PathEnv:      []string{"OPENCODE_DB", "OPENCODE_DATA_DIR", "XDG_DATA_HOME"},
		Binaries:     []string{"opencode"},
		Capabilities: []string{collectors.CapBillable, collectors.CapCacheTokens, collectors.CapReasoning, collectors.CapReportedCost},
		EmptyStates: map[model.SourceStatus]string{
			model.SourceNotInstalled:      "OpenCode was not found on this computer. seetok looks in $OPENCODE_DB, $OPENCODE_DATA_DIR, $XDG_DATA_HOME/opencode and ~/.local/share/opencode; add another location with --opencode-path or SEETOK_OPENCODE_PATHS.",
			model.SourceInstalledNoData:   "OpenCode is installed but has no usage data yet. Data appears after the first conversation with a model.",
			model.SourceUnsupportedFormat: "This version of OpenCode stores data in a format seetok does not know yet. Run seetok doctor and open an issue.",
		},
	}
}

// Installed implements collectors.Collector.
func (c *Collector) Installed(_ context.Context, cfg collectors.SourceConfig) collectors.InstallInfo {
	goos := cmp.Or(cfg.GOOS, runtime.GOOS)
	if ii := collectors.DetectInstalled(c.Descriptor(), goos); ii.Installed {
		return ii
	}
	for _, ps := range collectors.CandidatePaths(c.Descriptor(), collectors.SourceConfig{DefaultPaths: true, Home: cfg.Home, Env: cfg.Env, GOOS: goos}) {
		if st, err := os.Stat(ps.Path); err == nil && st.IsDir() {
			return collectors.InstallInfo{Installed: true, Evidence: "data directory"}
		}
	}
	return collectors.InstallInfo{}
}

// Discover implements collectors.Collector.
func (c *Collector) Discover(_ context.Context, cfg collectors.SourceConfig) ([]model.Source, error) {
	var out []model.Source
	seen := map[string]bool{}
	add := func(s model.Source) {
		if !seen[s.ID] {
			seen[s.ID] = true
			out = append(out, s)
		}
	}
	for _, ps := range collectors.CandidatePaths(c.Descriptor(), cfg) {
		rp, err := filepath.EvalSymlinks(ps.Path)
		if err != nil {
			if ps.Origin != model.OriginDefault {
				add(model.Source{ID: model.SourceIDFor(ID, ps.Path), Tool: ID, Kind: "sqlite", Path: ps.Path, Origin: ps.Origin,
					Status: model.SourceError, Detail: "path does not exist"})
			}
			continue
		}
		st, err := os.Stat(rp)
		if err != nil {
			continue
		}
		if st.Mode().IsRegular() {
			if strings.HasSuffix(rp, ".db") {
				add(model.Source{ID: model.SourceIDFor(ID, rp), Tool: ID, Kind: "sqlite", Path: rp, Origin: ps.Origin, Status: model.SourceOK})
			}
			continue
		}
		if db := findDB(rp); db != "" {
			add(model.Source{ID: model.SourceIDFor(ID, db), Tool: ID, Kind: "sqlite", Path: db, Origin: ps.Origin, Status: model.SourceOK})
		}
		if legacy := filepath.Join(rp, "storage", "message"); isDir(legacy) {
			add(model.Source{ID: model.SourceIDFor(ID, legacy), Tool: ID, Kind: "json-tree", Path: legacy, Origin: ps.Origin, Status: model.SourceOK})
		} else if filepath.Base(rp) == "message" && isDir(rp) {
			add(model.Source{ID: model.SourceIDFor(ID, rp), Tool: ID, Kind: "json-tree", Path: rp, Origin: ps.Origin, Status: model.SourceOK})
		}
	}
	return out, nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

var dbName = regexp.MustCompile(`^opencode(-[^/]+)?\.db$`)

// findDB returns opencode.db, else the first opencode-*.db of a data dir.
func findDB(dir string) string {
	if p := filepath.Join(dir, "opencode.db"); fileExists(p) {
		return p
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if dbName.MatchString(e.Name()) && e.Type().IsRegular() {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// Collect implements collectors.Collector.
func (c *Collector) Collect(ctx context.Context, src model.Source, cp collectors.Checkpoints, sink collectors.Sink) (model.SourceStats, error) {
	if src.Kind == "json-tree" {
		return collectLegacy(ctx, src, cp, sink)
	}
	return collectSQLite(ctx, src, cp, sink)
}

// Decoder: only metadata fields (plan 7.6 rule 1).

type cacheTokens struct {
	Read  int64 `json:"read"`
	Write int64 `json:"write"`
}

type tokens struct {
	Input     *int64       `json:"input"`
	Output    *int64       `json:"output"`
	Reasoning int64        `json:"reasoning"`
	Cache     *cacheTokens `json:"cache"`
}

type msgTime struct {
	Created   jsonNum `json:"created"`
	Completed jsonNum `json:"completed"`
}

type msgModel struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerID"`
	ModelID    string `json:"modelID"`
}

type msgPath struct {
	Cwd  string `json:"cwd"`
	Root string `json:"root"`
}

type message struct {
	ID         string    `json:"id"`
	SessionID  string    `json:"sessionID"`
	Role       string    `json:"role"`
	Type       string    `json:"type"`
	Time       *msgTime  `json:"time"`
	ModelID    string    `json:"modelID"`
	ProviderID string    `json:"providerID"`
	Model      *msgModel `json:"model"`
	Tokens     *tokens   `json:"tokens"`
	Cost       *jsonNum  `json:"cost"`
	Path       *msgPath  `json:"path"`
	Finish     string    `json:"finish"` // "error" on failed requests (no tokens)
}

// rowMeta carries what the SQL row knows outside data. Role is the row type
// when the query filters on it; Project comes from the session tables.
type rowMeta struct {
	ID, Session, Role, Project string
}

// jsonNum keeps the exact text of a JSON number.
type jsonNum string

// UnmarshalJSON accepts numbers (and numeric strings).
func (n *jsonNum) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" {
		*n = ""
		return nil
	}
	if _, ok := new(big.Rat).SetString(s); !ok {
		return errors.New("not a number")
	}
	*n = jsonNum(s)
	return nil
}

func (n jsonNum) int64() (int64, bool) {
	if n == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(string(n), 10, 64)
	if err != nil {
		f, ok := new(big.Rat).SetString(string(n))
		if !ok || !f.IsInt() {
			return 0, false
		}
		return f.Num().Int64(), true
	}
	return v, true
}

// decode turns one assistant message JSON into an event. row holds the values
// the SQL row provides (empty for the legacy JSON tree); data wins when both
// are present.
func decode(data []byte, row rowMeta, format string, stats *model.SourceStats) (model.UsageEvent, bool) {
	var m message
	if err := json.Unmarshal(data, &m); err != nil {
		if _, ok := errors.AsType[*json.SemanticError](err); ok {
			stats.Skip(collectors.SkipInvalidValue)
		} else {
			stats.Skip(collectors.SkipMalformedJSON)
		}
		return model.UsageEvent{}, false
	}
	role := cmp.Or(m.Role, m.Type, row.Role)
	if role == "" {
		stats.Skip(collectors.SkipUnknownFormat)
		return model.UsageEvent{}, false
	}
	if role != "assistant" {
		return model.UsageEvent{}, false
	}
	id := cmp.Or(m.ID, row.ID)
	if id == "" {
		stats.Skip(collectors.SkipMissingID)
		return model.UsageEvent{}, false
	}
	if m.Tokens == nil && m.Finish == "error" {
		return model.UsageEvent{}, false // failed request: OpenCode records no usage
	}
	if m.Tokens == nil || m.Tokens.Input == nil || m.Tokens.Output == nil {
		stats.Skip(collectors.SkipMissingUsage)
		return model.UsageEvent{}, false
	}
	modelID, provider := m.ModelID, m.ProviderID
	if m.Model != nil {
		modelID = cmp.Or(modelID, cmp.Or(m.Model.ID, m.Model.ModelID))
		provider = cmp.Or(provider, m.Model.ProviderID)
	}
	if modelID == "" {
		stats.Skip(collectors.SkipMissingModel)
		return model.UsageEvent{}, false
	}
	var ms int64
	var ok bool
	if m.Time != nil {
		if ms, ok = m.Time.Completed.int64(); !ok {
			ms, ok = m.Time.Created.int64()
		}
	}
	if !ok || ms <= 0 {
		stats.Skip(collectors.SkipMissingTimestamp)
		return model.UsageEvent{}, false
	}
	t := m.Tokens
	tk := model.TokenCounts{Input: *t.Input, Output: *t.Output, Reasoning: t.Reasoning}
	if t.Cache != nil {
		tk.CacheRead, tk.CacheWrite5m = t.Cache.Read, t.Cache.Write
	}
	if !collectors.ValidTokens(tk.Input, tk.Output, tk.Reasoning, tk.CacheRead, tk.CacheWrite5m) {
		stats.Skip(collectors.SkipInvalidValue)
		return model.UsageEvent{}, false
	}
	// R3: reasoning semantics are pinned per writer format in ReasoningRules.
	rio, verified := ReasoningRules[format]
	tk.ReasoningInOutput = rio
	if !verified && tk.Reasoning > 0 {
		stats.Skip(collectors.CountReasoningUnverif)
	}
	session := cmp.Or(row.Session, m.SessionID)
	project := row.Project
	if m.Path != nil {
		project = cmp.Or(rootOr(m.Path.Root, m.Path.Cwd), project)
	}
	if provider == "" {
		provider = "unknown"
	}
	ev := model.UsageEvent{
		Key: model.EventKey(ID, "msg:"+id), Tool: ID, Provider: strings.ToLower(provider), Model: model.NormalizeModelID(modelID), ModelRaw: modelID,
		SessionID: ID + ":" + session, Timestamp: time.UnixMilli(ms).UTC(), Tokens: tk,
		Origin: model.Origin{FormatVersion: format, RowRef: id, Offset: -1},
	}
	if project != "" {
		ev.ProjectPath = filepath.Clean(project)
	}
	ev.ProjectID = model.ProjectIDFor(ev.ProjectPath)
	if m.Cost != nil && *m.Cost != "" {
		if r, ok := new(big.Rat).SetString(string(*m.Cost)); ok && r.Sign() >= 0 {
			if v, err := model.RoundRat(r.Mul(r, big.NewRat(model.PicoPerUSD, 1))); err == nil {
				ev.ReportedCostPicoUSD = new(v)
			}
		}
	}
	return ev, true
}

// rootOr prefers the project root unless it is empty or "/".
func rootOr(root, cwd string) string {
	if root == "" || root == "/" {
		return cmp.Or(cwd, root)
	}
	return root
}

// ReasoningRules pins, per format, whether output already includes reasoning.
// A format absent from the map is unverified: reasoning is shown separately
// and counted as reasoning_semantics_unverified (plan R3).
//
// session_message: verified on OpenCode 2.4.5 against a mock endpoint
// (upstream output 200 with 50 reasoning was stored as output 150, reasoning
// 50), so output excludes reasoning and both are billed.
var ReasoningRules = map[string]bool{
	"opencode-sqlite/session_message": false,
}

func collectSQLite(ctx context.Context, src model.Source, cp collectors.Checkpoints, sink collectors.Sink) (model.SourceStats, error) {
	var stats model.SourceStats
	stats.FilesSeen = 1
	fileID := model.FileIDFor(src.ID, filepath.Base(src.Path))
	state, err := sqlitesrc.State(src.Path)
	if err != nil {
		return stats, err
	}
	if prev, ok := cp[fileID]; ok && prev.Inode == state.Inode && prev.Size == state.Size && prev.ModTime.Equal(state.MTime) &&
		prev.WALSize == state.WALSize && prev.WALMTime.Equal(state.WALMTime) {
		return stats, nil // unchanged
	}
	stats.FilesChanged = 1
	snap, err := sqlitesrc.Open(ctx, src.Path, sqlitesrc.Options{SnapshotRoot: sqlitesrc.SnapshotRoot, Allowed: Statements})
	if err != nil {
		return stats, err
	}
	defer snap.Close()
	stats.BytesRead = state.Size + state.WALSize
	tables, err := snap.Tables(ctx)
	if err != nil {
		return stats, err
	}
	known := false
	if slices.Contains(tables, "message") {
		cols, _ := snap.Columns(ctx, "message")
		if hasAll(cols, "id", "session_id", "data") {
			known = true
			if err := scanRows(ctx, snap, qMessage, "opencode-sqlite/message", nil, src, fileID, &stats, sink); err != nil {
				return stats, err
			}
		}
	}
	if slices.Contains(tables, "session_message") {
		cols, _ := snap.Columns(ctx, "session_message")
		if hasAll(cols, "session_id", "type", "data") {
			known = true
			q := qSessionMessageNoID
			if slices.Contains(cols, "id") {
				q = qSessionMessage
			}
			projects, err := sessionProjects(ctx, snap, tables)
			if err != nil {
				return stats, err
			}
			if err := scanRows(ctx, snap, q, "opencode-sqlite/session_message", projects, src, fileID, &stats, sink); err != nil {
				return stats, err
			}
		}
	}
	if !known {
		stats.RecordsRead++
		stats.Skip(collectors.SkipUnknownFormat)
		return stats, nil
	}
	return stats, sink.Checkpoint(model.SourceFile{
		ID: fileID, SourceID: src.ID, RelPath: filepath.Base(src.Path), Inode: state.Inode, Size: state.Size,
		ModTime: state.MTime, WALSize: state.WALSize, WALMTime: state.WALMTime, Offset: -1,
	})
}

func hasAll(cols []string, want ...string) bool {
	for _, w := range want {
		if !slices.Contains(cols, w) {
			return false
		}
	}
	return true
}

// sessionProjects maps session id -> project path from session_v2 (and
// project.worktree when that table exists). Missing tables give an empty map.
func sessionProjects(ctx context.Context, snap *sqlitesrc.Snapshot, tables []string) (map[string]string, error) {
	if !slices.Contains(tables, "session_v2") {
		return nil, nil
	}
	cols, _ := snap.Columns(ctx, "session_v2")
	if !hasAll(cols, "id", "directory") {
		return nil, nil
	}
	q := qSessionDir
	if slices.Contains(tables, "project") && slices.Contains(cols, "project_id") {
		if pc, _ := snap.Columns(ctx, "project"); hasAll(pc, "id", "worktree") {
			q = qSessionProject
		}
	}
	rows, err := snap.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, dir, root any
		if rows.Scan(&id, &dir, &root) != nil {
			continue
		}
		if p := rootOr(toString(root), toString(dir)); p != "" {
			out[toString(id)] = p
		}
	}
	return out, rows.Err()
}

func scanRows(ctx context.Context, snap *sqlitesrc.Snapshot, q, format string, projects map[string]string, src model.Source, fileID string, stats *model.SourceStats, sink collectors.Sink) error {
	rows, err := snap.Query(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var id, session any
		var data []byte
		if err := rows.Scan(&id, &session, &data); err != nil {
			stats.Skip(collectors.SkipInvalidValue)
			continue
		}
		stats.RecordsRead++
		var ev model.UsageEvent
		var ok bool
		collectors.RecoverRecord(stats, func() {
			row := rowMeta{Session: toString(session), Project: projects[toString(session)]}
			if q != qSessionMessageNoID { // rowid is not a message id
				row.ID = toString(id)
			}
			if format == "opencode-sqlite/session_message" {
				row.Role = "assistant" // the query filters on type
			}
			ev, ok = decode(data, row, format, stats)
		})
		if !ok {
			continue
		}
		ev.Origin.SourceID, ev.Origin.FileID = src.ID, fileID
		ev.Origin.RowRef = strings.TrimPrefix(format, "opencode-sqlite/") + ":" + ev.Origin.RowRef
		if err := sink.Event(ev); err != nil {
			return err
		}
	}
	return rows.Err()
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	return ""
}

var legacyFile = regexp.MustCompile(`^[^/]+/msg_[^/]+\.json$`)

func collectLegacy(ctx context.Context, src model.Source, cp collectors.Checkpoints, sink collectors.Sink) (model.SourceStats, error) {
	var stats model.SourceStats
	err := filepath.WalkDir(src.Path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == src.Path {
				return err
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(src.Path, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && strings.Contains(rel, "/") {
				return filepath.SkipDir
			}
			return nil
		}
		if !legacyFile.MatchString(rel) {
			return nil
		}
		stats.FilesSeen++
		fileID := model.FileIDFor(src.ID, rel)
		st, err := sourcefs.StatPath(p)
		if err != nil {
			return nil
		}
		if prev, ok := cp[fileID]; ok && prev.Inode == st.Inode && prev.Size == st.Size && prev.ModTime.Equal(st.ModTime) {
			return nil
		}
		rp, err := sourcefs.Resolve(src.Path, p)
		if err != nil {
			return nil
		}
		data, err := sourcefs.ReadFile(rp, 16<<20)
		if err != nil {
			stats.Skip(collectors.SkipTooLarge)
			return nil
		}
		stats.FilesChanged++
		stats.RecordsRead++
		stats.BytesRead += int64(len(data))
		var ev model.UsageEvent
		var ok bool
		collectors.RecoverRecord(&stats, func() {
			ev, ok = decode(data, rowMeta{Session: filepath.Base(filepath.Dir(p))}, "opencode-json/legacy", &stats)
		})
		if ok {
			ev.Origin.SourceID, ev.Origin.FileID = src.ID, fileID
			if err := sink.Event(ev); err != nil {
				return err
			}
		}
		return sink.Checkpoint(model.SourceFile{ID: fileID, SourceID: src.ID, RelPath: rel, Inode: st.Inode, Device: st.Device,
			Size: st.Size, ModTime: st.ModTime, Offset: st.Size})
	})
	return stats, err
}
