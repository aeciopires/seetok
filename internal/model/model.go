// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package model holds the normalized types shared by every layer of seetok.
// No type in this package ever carries message text or other content (privacy
// rules, plan 7.6).
package model

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
)

// Tool identifies the AI tool (harness) that produced the usage data.
// The core defines no constants: each collector brick declares its own id
// (e.g. "claude-code", "opencode", "cursor") in its Descriptor.
type Tool string

// TokenCounts holds the token usage of one event. All values are >= 0.
type TokenCounts struct {
	Input        int64 `json:"in"`   // uncached input tokens
	Output       int64 `json:"out"`  // output tokens as written by the source (see ReasoningInOutput)
	CacheRead    int64 `json:"cr"`   // cache hits
	CacheWrite5m int64 `json:"cw5"`  // short-TTL cache writes (or unknown TTL, see CacheWriteTTLKnown)
	CacheWrite1h int64 `json:"cw1h"` // long-TTL cache writes
	Reasoning    int64 `json:"rs"`   // reasoning/thinking tokens

	// ReasoningInOutput is true when Output already includes Reasoning.
	// Totals and costs never add Reasoning on top of Output in that case.
	ReasoningInOutput  bool `json:"rio"`
	CacheWriteTTLKnown bool `json:"ttl"` // false: the source gave only a total cache write
}

// BilledOutput is the output that is priced: Output plus Reasoning when the
// source reports reasoning separately.
func (t TokenCounts) BilledOutput() int64 {
	if t.ReasoningInOutput {
		return t.Output
	}
	return t.Output + t.Reasoning
}

// CacheWrite is the total of both cache write TTLs.
func (t TokenCounts) CacheWrite() int64 { return t.CacheWrite5m + t.CacheWrite1h }

// PromptInput is the total prompt size used to select long-context tiers.
func (t TokenCounts) PromptInput() int64 { return t.Input + t.CacheRead + t.CacheWrite() }

func (t TokenCounts) fields() [6]int64 {
	return [6]int64{t.Input, t.Output, t.CacheRead, t.CacheWrite5m, t.CacheWrite1h, t.Reasoning}
}

// MoreCompleteThan reports whether t is greater or equal to o on every token
// field and greater on at least one (idempotent upsert rule, plan 6.2).
func (t TokenCounts) MoreCompleteThan(o TokenCounts) bool {
	a, b := t.fields(), o.fields()
	greater := false
	for i := range a {
		if a[i] < b[i] {
			return false
		}
		if a[i] > b[i] {
			greater = true
		}
	}
	return greater
}

// ServerToolUse counts billable server-side tool calls (e.g. web search).
type ServerToolUse struct {
	WebSearch int64 `json:"ws,omitzero"`
	WebFetch  int64 `json:"wf,omitzero"`
}

// PriceStatus tells how complete the estimated cost of an event is.
type PriceStatus string

// Price statuses.
const (
	PricePriced       PriceStatus = "priced"        // every component had a price
	PricePartial      PriceStatus = "partial"       // a modifier/tier/component price was unknown: lower bound only
	PriceUnknownModel PriceStatus = "unknown_model" // no price for the model: cost is nil, never guessed
	PriceNotBillable  PriceStatus = "not_billable"  // activity without billed tokens (e.g. Cursor local data)
)

// UsageEvent is one billable model call (or one activity record) normalized
// from a source. It never carries message text.
type UsageEvent struct {
	Key       string    `json:"key"` // idempotency key (plan 6.2)
	Tool      Tool      `json:"tool"`
	Provider  string    `json:"prov"`                // anthropic, openai, google, ... ("unknown" if absent)
	Model     string    `json:"model"`               // normalized model id (pricing key)
	ModelRaw  string    `json:"model_raw,omitempty"` // as written by the tool
	ProjectID string    `json:"proj"`                // Project.ID
	SessionID string    `json:"sess"`                // Session.ID (tool-prefixed)
	Timestamp time.Time `json:"ts"`                  // UTC

	Tokens      TokenCounts   `json:"tok"`
	ServerTools ServerToolUse `json:"srv,omitzero"`
	ServiceTier string        `json:"tier,omitempty"` // pricing modifiers, as given by the source
	Speed       string        `json:"speed,omitempty"`
	Geo         string        `json:"geo,omitempty"`
	Sidechain   bool          `json:"side,omitzero"` // subagent call
	ContextPeak int64         `json:"ctx,omitzero"`  // context window peak (activity sources); never priced

	CostPicoUSD         *int64      `json:"cost,omitempty"`  // estimated cost; nil when unknown
	ReportedCostPicoUSD *int64      `json:"rcost,omitempty"` // cost written by the source, kept separately
	PriceStatus         PriceStatus `json:"pst"`
	PriceTableVersion   string      `json:"ptv,omitempty"`

	// ProjectPath is the canonical absolute working directory; internal only.
	ProjectPath string `json:"-"`
	Origin      Origin `json:"-"` // internal; never exported
}

// Origin locates the record that produced the event (for debugging and
// idempotent re-reads). It never holds content.
type Origin struct {
	SourceID      string
	FileID        string
	Offset        int64  // byte offset of the line (JSONL); -1 for SQLite
	RowRef        string // table:primary key (SQLite), message id (JSON)
	FormatVersion string
	ToolVersion   string
	SnapshotID    int64
	CollectedAt   time.Time
}

// Project is a working directory seen in the sources.
type Project struct {
	ID          string `json:"id"`
	Path        string `json:"-"` // never exported unless --project-names=full (through DisplayName)
	DisplayName string `json:"name"`
	Alias       string `json:"alias,omitempty"`
}

// Session groups events of one conversation of one tool. It has no title,
// summary or first prompt: they are derived from content.
type Session struct {
	ID        string      `json:"id"` // "<tool>:<native session id>"
	Tool      Tool        `json:"tool"`
	ProjectID string      `json:"proj"`
	StartedAt time.Time   `json:"start"`
	EndedAt   time.Time   `json:"end"`
	Events    int64       `json:"events"`
	Models    []string    `json:"models"`
	Subagents int64       `json:"subagents,omitzero"`
	Tokens    TokenTotals `json:"tokens"`
	CostPico  int64       `json:"cost"`
	Unpriced  int64       `json:"unpriced,omitzero"`
	// ContextPeak is the largest context window reported (activity sources).
	ContextPeak int64 `json:"ctx,omitzero"`
}

// TokenTotals is an aggregated token count (billed output already resolved).
type TokenTotals struct {
	Input        int64 `json:"in"`
	Output       int64 `json:"out"` // billed output
	CacheRead    int64 `json:"cr"`
	CacheWrite5m int64 `json:"cw5"`
	CacheWrite1h int64 `json:"cw1h"`
	Reasoning    int64 `json:"rs"`
}

// Total returns the token total used everywhere in the UI.
func (t TokenTotals) Total() int64 {
	return t.Input + t.Output + t.CacheRead + t.CacheWrite5m + t.CacheWrite1h
}

// Add accumulates o into t.
func (t *TokenTotals) Add(o TokenTotals) {
	t.Input += o.Input
	t.Output += o.Output
	t.CacheRead += o.CacheRead
	t.CacheWrite5m += o.CacheWrite5m
	t.CacheWrite1h += o.CacheWrite1h
	t.Reasoning += o.Reasoning
}

// Totals converts the counts of one event to aggregated totals.
func (t TokenCounts) Totals() TokenTotals {
	return TokenTotals{
		Input: t.Input, Output: t.BilledOutput(), CacheRead: t.CacheRead,
		CacheWrite5m: t.CacheWrite5m, CacheWrite1h: t.CacheWrite1h, Reasoning: t.Reasoning,
	}
}

// SourceOrigin tells where a source path came from.
type SourceOrigin string

// Source origins.
const (
	OriginDefault SourceOrigin = "default"
	OriginConfig  SourceOrigin = "config"
	OriginEnv     SourceOrigin = "env"
	OriginFlag    SourceOrigin = "flag"
)

// SourceStatus is the state shown in the source cards and in doctor.
type SourceStatus string

// Source statuses.
const (
	SourceNotInstalled      SourceStatus = "not_installed"
	SourceInstalledNoData   SourceStatus = "installed_no_data"
	SourceOK                SourceStatus = "ok"
	SourceUnsupportedFormat SourceStatus = "unsupported_format"
	SourcePermissionDenied  SourceStatus = "permission_denied"
	SourceError             SourceStatus = "error"
	SourceDisabled          SourceStatus = "disabled"
)

// AllSourceStatuses lists every status in display order.
var AllSourceStatuses = []SourceStatus{
	SourceOK, SourceInstalledNoData, SourceNotInstalled, SourceUnsupportedFormat,
	SourcePermissionDenied, SourceError, SourceDisabled,
}

// Source is one location of usage data of one tool.
type Source struct {
	ID            string       `json:"id"`
	Tool          Tool         `json:"tool"`
	Kind          string       `json:"kind"` // jsonl-tree | sqlite | json-tree
	Path          string       `json:"-"`    // never exported
	Origin        SourceOrigin `json:"origin"`
	Status        SourceStatus `json:"status"`
	FormatVersion string       `json:"format,omitempty"`
	ToolVersion   string       `json:"tool_version,omitempty"`
	LastSeenAt    time.Time    `json:"last_seen,omitzero"`
	Detail        string       `json:"detail,omitempty"` // sanitized status detail, no paths
}

// SourceFile is the incremental checkpoint of one file of a source.
type SourceFile struct {
	ID        string
	SourceID  string
	RelPath   string // relative to the source root; never exported
	Device    uint64
	Inode     uint64
	Size      int64
	ModTime   time.Time
	Offset    int64  // byte offset after the last complete, committed line (JSONL)
	HeadHash  string // sha256 of the first min(4 KiB, size) bytes
	WALSize   int64
	WALMTime  time.Time
	HighWater map[string]string
}

// SnapshotStatus is the state of one collection run.
type SnapshotStatus string

// Snapshot statuses.
const (
	SnapshotRunning   SnapshotStatus = "running"
	SnapshotCompleted SnapshotStatus = "completed"
	SnapshotFailed    SnapshotStatus = "failed"
	SnapshotCanceled  SnapshotStatus = "canceled"
)

// Snapshot is one collection run.
type Snapshot struct {
	ID         int64                  `json:"id"`
	Trigger    string                 `json:"trigger"` // cli | startup | interval | manual
	Status     SnapshotStatus         `json:"status"`
	StartedAt  time.Time              `json:"started_at"`
	FinishedAt *time.Time             `json:"finished_at,omitempty"`
	Error      string                 `json:"error,omitempty"`
	PerSource  map[string]SourceStats `json:"sources,omitempty"`
}

// SourceStats are the counters of one source in one run.
type SourceStats struct {
	FilesSeen       int64            `json:"files_seen"`
	FilesChanged    int64            `json:"files_changed"`
	FilesRewound    int64            `json:"files_rewound,omitzero"`
	BytesRead       int64            `json:"bytes_read"`
	RecordsRead     int64            `json:"records_read"`
	EventsNew       int64            `json:"events_new"`
	EventsUpdated   int64            `json:"events_updated"`
	EventsDuplicate int64            `json:"events_duplicate"`
	Skipped         map[string]int64 `json:"skipped,omitempty"`
}

// Skip increments a skip reason counter.
func (s *SourceStats) Skip(reason string) {
	if s.Skipped == nil {
		s.Skipped = map[string]int64{}
	}
	s.Skipped[reason]++
}

// Add merges o into s.
func (s *SourceStats) Add(o SourceStats) {
	s.FilesSeen += o.FilesSeen
	s.FilesChanged += o.FilesChanged
	s.FilesRewound += o.FilesRewound
	s.BytesRead += o.BytesRead
	s.RecordsRead += o.RecordsRead
	s.EventsNew += o.EventsNew
	s.EventsUpdated += o.EventsUpdated
	s.EventsDuplicate += o.EventsDuplicate
	for k, v := range o.Skipped {
		if s.Skipped == nil {
			s.Skipped = map[string]int64{}
		}
		s.Skipped[k] += v
	}
}

// CurrencyRate is a USD exchange rate used for display.
type CurrencyRate struct {
	Code   string    `json:"code"`    // ISO 4217
	PerUSD string    `json:"per_usd"` // decimal string
	AsOf   time.Time `json:"as_of"`
	Source string    `json:"source"` // user | bcb-ptax | identity
}

var (
	dateSuffix    = regexp.MustCompile(`[-@](\d{8})$`)
	bracketSuffix = regexp.MustCompile(`\[[^\]]*\]$`)
)

// NormalizeModelID turns a model id as written by a tool into the normalized
// id used for grouping and pricing: lowercase, no "[1m]"-style suffix, no
// "-YYYYMMDD"/"@YYYYMMDD" date suffix.
func NormalizeModelID(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	m = bracketSuffix.ReplaceAllString(m, "")
	return dateSuffix.ReplaceAllString(m, "")
}

// HashID returns hex(sha256(parts joined by "|"))[:16].
func HashID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

// EventKey returns the idempotency key hex(sha256(tool | natural id)).
func EventKey(tool Tool, natural string) string {
	sum := sha256.Sum256([]byte(string(tool) + "|" + natural))
	return hex.EncodeToString(sum[:])
}

// ProjectIDFor returns the project id of a canonical absolute path.
func ProjectIDFor(path string) string {
	if path == "" {
		return "unknown"
	}
	return HashID(path)
}

// SourceIDFor returns the source id of a tool and canonical path.
func SourceIDFor(tool Tool, path string) string { return HashID(string(tool), path) }

// FileIDFor returns the id of a file inside a source.
func FileIDFor(sourceID, rel string) string { return HashID(sourceID, rel) }
