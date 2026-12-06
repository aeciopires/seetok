// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package claude is the Claude Code collector brick (plan 7.3). It reads only
// projects/<dir>/<session>.jsonl and projects/<dir>/<session>/subagents/agent-*.jsonl
// and decodes only usage metadata.
package claude

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/sourcefs"
)

// ID is the stable tool id.
const ID = "claude-code"

// Collector implements collectors.Collector.
type Collector struct {
	// Workers is the number of files parsed in parallel (--parse-workers).
	Workers int
}

func init() { registry.Register(&Collector{}) }

// SetWorkers configures parallel parsing.
func (c *Collector) SetWorkers(n int) { c.Workers = n }

// Descriptor implements collectors.Collector.
func (c *Collector) Descriptor() collectors.Descriptor {
	return collectors.Descriptor{
		ID: ID, Order: 10, Short: "claude", DisplayName: "Claude Code", Vendor: "Anthropic",
		IconSVG:     "M4 4h4v4H4zM10 4h4v4h-4zM16 4h4v4h-4zM4 10h4v4H4zM16 10h4v4h-4zM4 16h4v4H4zM10 16h4v4h-4zM16 16h4v4h-4z",
		DocsURL:     "https://github.com/aeciopires/seetok/blob/main/docs/collectors/claude-code.md",
		UpstreamURL: "https://code.claude.com/docs/en/claude-directory",
		DefaultPaths: map[string][]string{
			"linux":  {"$CLAUDE_CONFIG_DIR/projects", "~/.claude/projects", "~/.config/claude/projects"},
			"darwin": {"$CLAUDE_CONFIG_DIR/projects", "~/.claude/projects"},
		},
		PathEnv:      []string{"CLAUDE_CONFIG_DIR"},
		Binaries:     []string{"claude"},
		Capabilities: []string{collectors.CapBillable, collectors.CapCacheTokens, collectors.CapReasoning},
		EmptyStates: map[model.SourceStatus]string{
			model.SourceNotInstalled:      "Claude Code was not found on this computer. seetok looks in $CLAUDE_CONFIG_DIR/projects and ~/.claude/projects; add another location with --claude-path or SEETOK_CLAUDE_PATHS.",
			model.SourceInstalledNoData:   "Claude Code is installed but has no usage data yet. Data appears after the first conversation. Claude Code deletes transcripts after 30 days by default; keep history with a persistent --data-dir.",
			model.SourceUnsupportedFormat: "This version of Claude Code stores data in a format seetok does not know yet. Run seetok doctor and open an issue.",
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
	for _, t := range []string{"$CLAUDE_CONFIG_DIR", "~/.claude"} {
		if p := collectors.ExpandTemplate(t, cfg.Home, cfg.Env); p != "" {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return collectors.InstallInfo{Installed: true, Evidence: "data directory"}
			}
		}
	}
	return collectors.InstallInfo{}
}

// Discover implements collectors.Collector.
func (c *Collector) Discover(_ context.Context, cfg collectors.SourceConfig) ([]model.Source, error) {
	var out []model.Source
	seen := map[string]bool{}
	for _, ps := range collectors.CandidatePaths(c.Descriptor(), cfg) {
		p, kind, err := resolveRoot(ps.Path)
		if err != nil {
			if ps.Origin == model.OriginDefault && errors.Is(err, fs.ErrNotExist) {
				continue // default path absent: not a source
			}
			out = append(out, model.Source{
				ID: model.SourceIDFor(ID, ps.Path), Tool: ID, Kind: "jsonl-tree", Path: ps.Path, Origin: ps.Origin,
				Status: statusFor(err), Detail: detailFor(err),
			})
			continue
		}
		id := model.SourceIDFor(ID, p)
		if seen[id] {
			continue // the same location reached through two paths
		}
		seen[id] = true
		out = append(out, model.Source{ID: id, Tool: ID, Kind: kind, Path: p, Origin: ps.Origin, Status: model.SourceOK})
	}
	return out, nil
}

func statusFor(err error) model.SourceStatus {
	if errors.Is(err, fs.ErrNotExist) {
		return model.SourceError
	}
	return collectors.StatusFromError(err)
}

func detailFor(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "path does not exist"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, sourcefs.ErrNotRegular):
		return "not a regular file or directory"
	}
	return "cannot read the path"
}

// resolveRoot accepts the tool root (~/.claude), the projects dir, a project
// dir or a single .jsonl file.
func resolveRoot(p string) (string, string, error) {
	rp, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", "", err
	}
	st, err := os.Stat(rp)
	if err != nil {
		return "", "", err
	}
	if st.Mode().IsRegular() {
		if !strings.HasSuffix(rp, ".jsonl") {
			return "", "", sourcefs.ErrNotRegular
		}
		return rp, "jsonl-file", nil
	}
	if !st.IsDir() {
		return "", "", sourcefs.ErrNotRegular
	}
	if sub := filepath.Join(rp, "projects"); isDir(sub) {
		return sub, "jsonl-tree", nil
	}
	return rp, "jsonl-tree", nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// allowed matches the only files ever opened, relative to the source root.
var allowed = regexp.MustCompile(`^(?:[^/]+/)?[^/]+\.jsonl$|^(?:[^/]+/)?[^/]+/subagents/agent-[^/]+\.jsonl$`)

// Allowed reports whether a relative path may be opened (tested).
func Allowed(rel string) bool {
	rel = filepath.ToSlash(rel)
	if !allowed.MatchString(rel) {
		return false
	}
	base := filepath.Base(rel)
	// Never history.jsonl or any other top-level file of the config dir.
	return base != "history.jsonl"
}

// ListFiles walks the source and returns the allowed files (relative paths).
// Directories are only listed; no other file is opened.
func ListFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // unreadable sub-directory: skip it
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if rel != "." && strings.Count(filepath.ToSlash(rel), "/") >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() || d.Type()&fs.ModeSymlink != 0 {
			if Allowed(rel) {
				out = append(out, rel)
			}
		}
		return nil
	})
	return out, err
}

// Collect implements collectors.Collector.
func (c *Collector) Collect(ctx context.Context, src model.Source, cp collectors.Checkpoints, sink collectors.Sink) (model.SourceStats, error) {
	var stats model.SourceStats
	root, files := src.Path, []string(nil)
	if src.Kind == "jsonl-file" {
		root, files = filepath.Dir(src.Path), []string{filepath.Base(src.Path)}
	} else {
		var err error
		if files, err = ListFiles(root); err != nil {
			return stats, err
		}
	}
	workers := max(1, c.Workers)
	jobs := make(chan string)
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for rel := range jobs {
				fst, err := collectFile(ctx, src, root, rel, cp, sink)
				mu.Lock()
				stats.Add(fst)
				if err != nil && firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		})
	}
feed:
	for _, rel := range files {
		select {
		case <-ctx.Done():
			break feed
		case jobs <- rel:
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return stats, err
	}
	return stats, firstErr
}

func collectFile(ctx context.Context, src model.Source, root, rel string, cp collectors.Checkpoints, sink collectors.Sink) (model.SourceStats, error) {
	var stats model.SourceStats
	stats.FilesSeen = 1
	path := filepath.Join(root, rel)
	fileID := model.FileIDFor(src.ID, rel)
	st, err := sourcefs.StatPath(path)
	if err != nil {
		return stats, nil // vanished between listing and stat
	}
	prev, had := cp[fileID]
	if had && prev.Device == st.Device && prev.Inode == st.Inode && prev.Size == st.Size && prev.ModTime.Equal(st.ModTime) {
		return stats, nil // unchanged: one stat only
	}
	rp, err := sourcefs.Resolve(root, path)
	if err != nil {
		stats.Skip(collectors.SkipUnknownFormat)
		return stats, nil
	}
	f, info, err := sourcefs.Open(rp)
	if err != nil {
		return stats, nil
	}
	defer f.Close()
	stats.FilesChanged = 1
	dev, ino := sourcefs.FileID(info)
	head, err := sourcefs.HeadHash(f, info.Size())
	if err != nil {
		return stats, nil
	}
	start := int64(0)
	if had && prev.Device == dev && prev.Inode == ino && info.Size() >= prev.Size && info.Size() >= prev.Offset {
		// Compare the prefix that was hashed at checkpoint time.
		if ph, err := sourcefs.HeadHash(f, prev.Size); err == nil && ph == prev.HeadHash {
			start = prev.Offset
		}
	}
	if had && start == 0 && prev.Offset > 0 {
		stats.FilesRewound = 1
	}
	sidechainFile := strings.Contains(filepath.ToSlash(rel), "/subagents/")
	r := sourcefs.NewJSONL(f, start)
	for line := range r.Lines() {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		stats.RecordsRead++
		if line.TooLong {
			stats.Skip(collectors.SkipTooLarge)
			continue
		}
		var ev model.UsageEvent
		var ok bool
		collectors.RecoverRecord(&stats, func() {
			ev, ok = decodeLine(line.Data, &stats)
		})
		if !ok {
			continue
		}
		if sidechainFile {
			ev.Sidechain = true
		}
		ev.Origin = model.Origin{SourceID: src.ID, FileID: fileID, Offset: line.Offset, FormatVersion: ev.Origin.FormatVersion, ToolVersion: ev.Origin.ToolVersion}
		if err := sink.Event(ev); err != nil {
			return stats, err
		}
	}
	stats.BytesRead = r.BytesRead()
	if r.Err() != nil {
		return stats, nil // I/O error: keep the old checkpoint, retry next time
	}
	// Re-stat through the descriptor: a file that shrank or was replaced
	// during the read keeps its old checkpoint (events are idempotent).
	after, err := f.Stat()
	if err != nil || after.Size() < r.End() {
		return stats, nil
	}
	if cur, err := sourcefs.StatPath(path); err != nil || cur.Inode != ino {
		return stats, nil
	}
	return stats, sink.Checkpoint(model.SourceFile{
		ID: fileID, SourceID: src.ID, RelPath: rel, Device: dev, Inode: ino, Size: info.Size(),
		ModTime: info.ModTime().UTC(), Offset: r.End(), HeadHash: head,
	})
}

// Decoder structs declare only metadata fields (plan 7.6 rule 1).

type cacheCreation struct {
	Ephemeral5m *int64 `json:"ephemeral_5m_input_tokens"`
	Ephemeral1h *int64 `json:"ephemeral_1h_input_tokens"`
}

type outputDetails struct {
	ThinkingTokens int64 `json:"thinking_tokens"`
}

type serverToolUse struct {
	WebSearchRequests int64 `json:"web_search_requests"`
	WebFetchRequests  int64 `json:"web_fetch_requests"`
}

type iteration struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

type usage struct {
	InputTokens              *int64         `json:"input_tokens"`
	OutputTokens             *int64         `json:"output_tokens"`
	CacheCreationInputTokens int64          `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64          `json:"cache_read_input_tokens"`
	CacheCreation            *cacheCreation `json:"cache_creation"`
	OutputTokensDetails      *outputDetails `json:"output_tokens_details"`
	ServerToolUse            *serverToolUse `json:"server_tool_use"`
	ServiceTier              string         `json:"service_tier"`
	Speed                    string         `json:"speed"`
	InferenceGeo             string         `json:"inference_geo"`
	Iterations               []iteration    `json:"iterations"`
}

type message struct {
	ID    string `json:"id"`
	Model string `json:"model"`
	Usage *usage `json:"usage"`
}

type record struct {
	Type        *string  `json:"type"`
	Timestamp   string   `json:"timestamp"`
	SessionID   string   `json:"sessionId"`
	Cwd         string   `json:"cwd"`
	Version     string   `json:"version"`
	IsSidechain bool     `json:"isSidechain"`
	RequestID   string   `json:"requestId"`
	UUID        string   `json:"uuid"`
	CostUSD     *float64 `json:"costUSD"`
	Message     *message `json:"message"`
}

var versionMajMin = regexp.MustCompile(`^(\d+)\.(\d+)`)

// decodeLine turns one JSONL line into an event. ok is false for lines that
// are not usage records (counted as skipped only when they should have been).
func decodeLine(data []byte, stats *model.SourceStats) (model.UsageEvent, bool) {
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		if _, ok := errors.AsType[*json.SemanticError](err); ok {
			stats.Skip(collectors.SkipInvalidValue)
		} else {
			stats.Skip(collectors.SkipMalformedJSON)
		}
		return model.UsageEvent{}, false
	}
	if r.Type == nil {
		stats.Skip(collectors.SkipUnknownFormat)
		return model.UsageEvent{}, false
	}
	if *r.Type != "assistant" {
		return model.UsageEvent{}, false // not a usage record
	}
	if r.Message == nil || r.Message.Usage == nil || r.Message.Usage.InputTokens == nil || r.Message.Usage.OutputTokens == nil {
		stats.Skip(collectors.SkipMissingUsage)
		return model.UsageEvent{}, false
	}
	m := r.Message
	if m.Model == "" {
		stats.Skip(collectors.SkipMissingModel)
		return model.UsageEvent{}, false
	}
	if m.Model == "<synthetic>" {
		stats.Skip(collectors.SkipSynthetic)
		return model.UsageEvent{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, r.Timestamp)
	if err != nil {
		stats.Skip(collectors.SkipMissingTimestamp)
		return model.UsageEvent{}, false
	}
	u := m.Usage
	tk := model.TokenCounts{Input: *u.InputTokens, Output: *u.OutputTokens, CacheRead: u.CacheReadInputTokens}
	format := "claude-jsonl/legacy"
	if u.CacheCreation != nil && (u.CacheCreation.Ephemeral5m != nil || u.CacheCreation.Ephemeral1h != nil) {
		if u.CacheCreation.Ephemeral5m != nil {
			tk.CacheWrite5m = *u.CacheCreation.Ephemeral5m
		}
		if u.CacheCreation.Ephemeral1h != nil {
			tk.CacheWrite1h = *u.CacheCreation.Ephemeral1h
		}
		tk.CacheWriteTTLKnown = true
		if mm := versionMajMin.FindStringSubmatch(r.Version); mm != nil {
			format = "claude-jsonl/" + mm[1] + "." + mm[2]
		} else {
			format = "claude-jsonl/unknown"
		}
	} else {
		tk.CacheWrite5m = u.CacheCreationInputTokens
	}
	if u.OutputTokensDetails != nil {
		tk.Reasoning = u.OutputTokensDetails.ThinkingTokens
	}
	tk.ReasoningInOutput = true // Anthropic output_tokens include thinking
	if !collectors.ValidTokens(tk.Input, tk.Output, tk.CacheRead, tk.CacheWrite5m, tk.CacheWrite1h, tk.Reasoning) {
		stats.Skip(collectors.SkipInvalidValue)
		return model.UsageEvent{}, false
	}
	if len(u.Iterations) > 0 {
		var in, out int64
		for _, it := range u.Iterations {
			in += it.InputTokens
			out += it.OutputTokens
		}
		if in != tk.Input || out != tk.Output {
			stats.Skip(collectors.SkipInvalidValue) // counted; the top level wins
		}
	}
	var natural string
	switch {
	case m.ID != "" && r.RequestID != "":
		natural = "msg:" + m.ID + "|req:" + r.RequestID
	case r.UUID != "":
		natural = "uuid:" + r.UUID
		stats.Skip(collectors.CountFallbackKey)
	default:
		natural = "hash:" + model.HashID(r.SessionID, r.Timestamp, m.Model,
			itoa(tk.Input), itoa(tk.Output), itoa(tk.CacheRead), itoa(tk.CacheWrite5m), itoa(tk.CacheWrite1h))
		stats.Skip(collectors.CountFallbackKey)
	}
	provider := "unknown"
	if strings.HasPrefix(strings.ToLower(m.Model), "claude-") {
		provider = "anthropic"
	}
	ev := model.UsageEvent{
		Key: model.EventKey(ID, natural), Tool: ID, Provider: provider, Model: model.NormalizeModelID(m.Model), ModelRaw: m.Model,
		SessionID: ID + ":" + r.SessionID, Timestamp: ts.UTC(), Tokens: tk,
		ServiceTier: u.ServiceTier, Speed: u.Speed, Geo: u.InferenceGeo, Sidechain: r.IsSidechain,
		ProjectPath: filepath.Clean(r.Cwd),
		Origin:      model.Origin{FormatVersion: format, ToolVersion: r.Version},
	}
	if r.Cwd == "" {
		ev.ProjectPath = ""
	}
	ev.ProjectID = model.ProjectIDFor(ev.ProjectPath)
	if u.ServerToolUse != nil {
		ev.ServerTools = model.ServerToolUse{WebSearch: u.ServerToolUse.WebSearchRequests, WebFetch: u.ServerToolUse.WebFetchRequests}
	}
	if r.CostUSD != nil && *r.CostUSD >= 0 {
		if f := new(big.Rat).SetFloat64(*r.CostUSD); f != nil {
			if v, err := model.RoundRat(f.Mul(f, big.NewRat(model.PicoPerUSD, 1))); err == nil {
				ev.ReportedCostPicoUSD = new(v)
			}
		}
	}
	return ev, true
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
