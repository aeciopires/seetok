// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package cursor is the Cursor collector brick (plan 7.5). It reads local
// data only (decision D5): conversations, models and activity from
// state.vscdb through a fixed SQL allow-list. ItemTable (which holds secrets)
// is never queried, no request is sent to cursor.com and no credential is used.
// Cursor shows activity, not billed usage: every event is not_billable.
package cursor

import (
	"cmp"
	"context"
	json "encoding/json/v2"
	"errors"
	"net/url"
	"os"
	"path/filepath"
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
const ID = "cursor"

// The only statements ever executed (plan 7.5).
const (
	QHeaders  = "SELECT composerId, workspaceId, createdAt, lastUpdatedAt, isSubagent FROM composerHeaders"
	QComposer = "SELECT key, value FROM cursorDiskKV WHERE key LIKE 'composerData:%'"
	QBubbles  = "SELECT key, value FROM cursorDiskKV WHERE key LIKE 'bubbleId:%'"
)

// Statements is the allow-list.
var Statements = []string{QHeaders, QComposer, QBubbles}

// Notice is shown wherever Cursor data appears.
const Notice = "Cursor does not store billed token usage locally, and seetok reads only local data, so Cursor shows activity, not billed usage."

// Collector implements collectors.Collector.
type Collector struct{}

func init() { registry.Register(&Collector{}) }

// Descriptor implements collectors.Collector.
func (c *Collector) Descriptor() collectors.Descriptor {
	return collectors.Descriptor{
		ID: ID, Order: 30, Short: "cursor", DisplayName: "Cursor", Vendor: "Anysphere",
		IconSVG:     "M5 3l14 9-6 1.5L10 20z",
		DocsURL:     "https://github.com/aeciopires/seetok/blob/main/docs/collectors/cursor.md",
		UpstreamURL: "https://docs.cursor.com/",
		DefaultPaths: map[string][]string{
			"linux":  {"$XDG_CONFIG_HOME/Cursor/User/globalStorage/state.vscdb", "~/.config/Cursor/User/globalStorage/state.vscdb"},
			"darwin": {"~/Library/Application Support/Cursor/User/globalStorage/state.vscdb"},
		},
		PathEnv:      []string{"XDG_CONFIG_HOME"},
		Binaries:     []string{"cursor"},
		AppBundles:   []string{"/Applications/Cursor.app"},
		Capabilities: []string{collectors.CapContextPeak},
		Notice:       Notice,
		EmptyStates: map[model.SourceStatus]string{
			model.SourceNotInstalled:      "Cursor was not found on this computer. seetok looks for User/globalStorage/state.vscdb in Cursor's configuration directory; add another location with --cursor-path or SEETOK_CURSOR_PATHS.",
			model.SourceInstalledNoData:   "Cursor is installed but has no conversations yet.",
			model.SourceUnsupportedFormat: "This version of Cursor stores data in a format seetok does not know yet. Run seetok doctor and open an issue.",
		},
	}
}

// Installed implements collectors.Collector.
func (c *Collector) Installed(_ context.Context, cfg collectors.SourceConfig) collectors.InstallInfo {
	goos := cfg.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if ii := collectors.DetectInstalled(c.Descriptor(), goos); ii.Installed {
		return ii
	}
	for _, t := range []string{"$XDG_CONFIG_HOME/Cursor", "~/.config/Cursor", "~/Library/Application Support/Cursor"} {
		if p := collectors.ExpandTemplate(t, cfg.Home, cfg.Env); p != "" {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return collectors.InstallInfo{Installed: true, Evidence: "data directory"}
			}
		}
	}
	return collectors.InstallInfo{}
}

// Discover implements collectors.Collector. A path may be state.vscdb, the
// globalStorage dir, the User dir or Cursor's config root.
func (c *Collector) Discover(_ context.Context, cfg collectors.SourceConfig) ([]model.Source, error) {
	var out []model.Source
	seen := map[string]bool{}
	for _, ps := range collectors.CandidatePaths(c.Descriptor(), cfg) {
		db := ""
		for _, cand := range []string{ps.Path, filepath.Join(ps.Path, "state.vscdb"),
			filepath.Join(ps.Path, "globalStorage", "state.vscdb"), filepath.Join(ps.Path, "User", "globalStorage", "state.vscdb")} {
			if rp, err := filepath.EvalSymlinks(cand); err == nil {
				if st, err := os.Stat(rp); err == nil && st.Mode().IsRegular() {
					db = rp
					break
				}
			}
		}
		if db == "" {
			if ps.Origin != model.OriginDefault {
				out = append(out, model.Source{ID: model.SourceIDFor(ID, ps.Path), Tool: ID, Kind: "sqlite", Path: ps.Path,
					Origin: ps.Origin, Status: model.SourceError, Detail: "state.vscdb not found"})
			}
			continue
		}
		id := model.SourceIDFor(ID, db)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, model.Source{ID: id, Tool: ID, Kind: "sqlite", Path: db, Origin: ps.Origin, Status: model.SourceOK})
	}
	return out, nil
}

type modelConfig struct {
	ModelName      string `json:"modelName"`
	SelectedModels []struct {
		ModelID string `json:"modelId"`
	} `json:"selectedModels"`
}

// composerData declares only allow-listed fields.
type composerData struct {
	V                 *int64       `json:"_v"`
	ComposerID        string       `json:"composerId"`
	CreatedAt         *int64       `json:"createdAt"`
	LastUpdatedAt     *int64       `json:"lastUpdatedAt"`
	ModelConfig       *modelConfig `json:"modelConfig"`
	ContextTokensUsed *int64       `json:"contextTokensUsed"`
	ContextTokenLimit *int64       `json:"contextTokenLimit"`
	UnifiedMode       string       `json:"unifiedMode"`
}

type tokenCount struct {
	InputTokens  *int64 `json:"inputTokens"`
	OutputTokens *int64 `json:"outputTokens"`
}

// bubble declares only allow-listed fields.
type bubble struct {
	BubbleID   string      `json:"bubbleId"`
	Type       *int64      `json:"type"`
	CreatedAt  string      `json:"createdAt"`
	TokenCount *tokenCount `json:"tokenCount"`
	RequestID  string      `json:"requestId"`
}

type header struct {
	workspaceID string
	isSubagent  bool
}

// Collect implements collectors.Collector.
func (c *Collector) Collect(ctx context.Context, src model.Source, cp collectors.Checkpoints, sink collectors.Sink) (model.SourceStats, error) {
	var stats model.SourceStats
	stats.FilesSeen = 1
	fileID := model.FileIDFor(src.ID, "state.vscdb")
	state, err := sqlitesrc.State(src.Path)
	if err != nil {
		return stats, err
	}
	if prev, ok := cp[fileID]; ok && prev.Inode == state.Inode && prev.Size == state.Size && prev.ModTime.Equal(state.MTime) &&
		prev.WALSize == state.WALSize && prev.WALMTime.Equal(state.WALMTime) {
		return stats, nil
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
	if !slices.Contains(tables, "cursorDiskKV") {
		stats.RecordsRead++
		stats.Skip(collectors.SkipUnknownFormat)
		return stats, nil
	}
	headers := map[string]header{}
	if slices.Contains(tables, "composerHeaders") {
		cols, _ := snap.Columns(ctx, "composerHeaders")
		if hasAll(cols, "composerId", "workspaceId", "createdAt", "lastUpdatedAt", "isSubagent") {
			rows, err := snap.Query(ctx, QHeaders)
			if err != nil {
				return stats, err
			}
			for rows.Next() {
				var id, ws any
				var created, updated, sub any
				if rows.Scan(&id, &ws, &created, &updated, &sub) == nil {
					headers[str(id)] = header{workspaceID: str(ws), isSubagent: str(sub) == "1"}
				}
			}
			rows.Close()
		}
	}
	workspaces := workspaceFolders(filepath.Dir(filepath.Dir(src.Path)))

	composers := map[string]composerData{}
	rows, err := snap.Query(ctx, QComposer)
	if err != nil {
		return stats, err
	}
	for rows.Next() {
		var key string
		var val []byte
		if rows.Scan(&key, &val) != nil {
			continue
		}
		var cd composerData
		collectors.RecoverRecord(&stats, func() {
			if err := json.Unmarshal(val, &cd); err != nil {
				stats.Skip(collectors.SkipMalformedJSON)
				return
			}
			if cd.ComposerID == "" {
				cd.ComposerID = strings.TrimPrefix(key, "composerData:")
			}
			composers[cd.ComposerID] = cd
		})
	}
	rows.Close()

	rows, err = snap.Query(ctx, QBubbles)
	if err != nil {
		return stats, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		var key string
		var val []byte
		if rows.Scan(&key, &val) != nil {
			continue
		}
		stats.RecordsRead++
		var ev model.UsageEvent
		var ok bool
		collectors.RecoverRecord(&stats, func() {
			ev, ok = decodeBubble(key, val, composers, headers, workspaces, &stats)
		})
		if !ok {
			continue
		}
		ev.Origin.SourceID, ev.Origin.FileID, ev.Origin.Offset = src.ID, fileID, -1
		if err := sink.Event(ev); err != nil {
			return stats, err
		}
	}
	if err := rows.Err(); err != nil {
		return stats, err
	}
	return stats, sink.Checkpoint(model.SourceFile{ID: fileID, SourceID: src.ID, RelPath: "state.vscdb", Inode: state.Inode,
		Size: state.Size, ModTime: state.MTime, WALSize: state.WALSize, WALMTime: state.WALMTime, Offset: -1})
}

func decodeBubble(key string, val []byte, composers map[string]composerData, headers map[string]header, workspaces map[string]string, stats *model.SourceStats) (model.UsageEvent, bool) {
	rest, ok := strings.CutPrefix(key, "bubbleId:")
	if !ok {
		return model.UsageEvent{}, false
	}
	composerID, bubbleID, _ := strings.Cut(rest, ":")
	var b bubble
	if err := json.Unmarshal(val, &b); err != nil {
		if _, ok := errors.AsType[*json.SemanticError](err); ok {
			stats.Skip(collectors.SkipInvalidValue)
		} else {
			stats.Skip(collectors.SkipMalformedJSON)
		}
		return model.UsageEvent{}, false
	}
	if b.Type == nil {
		stats.Skip(collectors.SkipUnknownFormat)
		return model.UsageEvent{}, false
	}
	if *b.Type != 2 {
		return model.UsageEvent{}, false // user bubble
	}
	bubbleID = cmp.Or(b.BubbleID, bubbleID)
	if composerID == "" || bubbleID == "" {
		stats.Skip(collectors.SkipMissingID)
		return model.UsageEvent{}, false
	}
	cd := composers[composerID]
	ts, err := time.Parse(time.RFC3339Nano, b.CreatedAt)
	if err != nil {
		switch {
		case cd.LastUpdatedAt != nil:
			ts = time.UnixMilli(*cd.LastUpdatedAt)
		case cd.CreatedAt != nil:
			ts = time.UnixMilli(*cd.CreatedAt)
		default:
			stats.Skip(collectors.SkipMissingTimestamp)
			return model.UsageEvent{}, false
		}
	}
	modelName := ""
	if cd.ModelConfig != nil {
		modelName = cd.ModelConfig.ModelName
		if modelName == "" && len(cd.ModelConfig.SelectedModels) > 0 {
			modelName = cd.ModelConfig.SelectedModels[0].ModelID
		}
	}
	if modelName == "" {
		modelName = "unknown"
	}
	var tk model.TokenCounts
	if tc := b.TokenCount; tc != nil && tc.InputTokens != nil && tc.OutputTokens != nil && *tc.InputTokens > 0 && *tc.OutputTokens > 0 &&
		collectors.ValidTokens(*tc.InputTokens, *tc.OutputTokens) {
		tk.Input, tk.Output, tk.ReasoningInOutput = *tc.InputTokens, *tc.OutputTokens, true
	} else {
		stats.Skip(collectors.SkipMissingUsage) // counted; the activity event is kept
	}
	format := "cursor-vscdb/unknown"
	if cd.V != nil {
		format = "cursor-vscdb/_v" + strconv.FormatInt(*cd.V, 10)
	}
	h := headers[composerID]
	ev := model.UsageEvent{
		Key: model.EventKey(ID, "composer:"+composerID+"|bubble:"+bubbleID), Tool: ID,
		Provider: providerOf(modelName), Model: modelName, ModelRaw: modelName,
		SessionID: ID + ":" + composerID, Timestamp: ts.UTC(), Tokens: tk, Sidechain: h.isSubagent,
		PriceStatus: model.PriceNotBillable,
		Origin:      model.Origin{FormatVersion: format, RowRef: "bubble:" + bubbleID},
	}
	if cd.ContextTokensUsed != nil && *cd.ContextTokensUsed > 0 {
		ev.ContextPeak = *cd.ContextTokensUsed
	}
	if folder := workspaces[h.workspaceID]; folder != "" {
		ev.ProjectPath = folder
	}
	ev.ProjectID = model.ProjectIDFor(ev.ProjectPath)
	return ev, true
}

// workspaceFolders maps workspace ids to folder paths from
// User/workspaceStorage/<id>/workspace.json (only the "folder" field).
func workspaceFolders(userDir string) map[string]string {
	out := map[string]string{}
	root := filepath.Join(userDir, "workspaceStorage")
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(root, e.Name(), "workspace.json")
		data, err := sourcefs.ReadFile(p, 64<<10)
		if err != nil {
			continue
		}
		var ws struct {
			Folder string `json:"folder"`
		}
		if json.Unmarshal(data, &ws) != nil || ws.Folder == "" {
			continue
		}
		if u, err := url.Parse(ws.Folder); err == nil && u.Scheme == "file" {
			out[e.Name()] = filepath.Clean(u.Path)
		}
	}
	return out
}

func providerOf(m string) string {
	m = strings.ToLower(m)
	switch {
	case strings.Contains(m, "claude"):
		return "anthropic"
	case strings.HasPrefix(m, "gpt") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "o4"):
		return "openai"
	case strings.Contains(m, "gemini"):
		return "google"
	case strings.Contains(m, "grok"):
		return "xai"
	}
	return "unknown"
}

func hasAll(cols []string, want ...string) bool {
	for _, w := range want {
		if !slices.Contains(cols, w) {
			return false
		}
	}
	return true
}

func str(v any) string {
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
