// SPDX-License-Identifier: GPL-3.0-only
// Shapes of the dashboard dataset (generator.Payload) and API answers.

export interface Currency {
  code: string;
  per_usd?: string;
  as_of?: string;
  source?: string;
  missing: boolean;
  fetched_at?: string;
  last_error?: string;
}

export interface Meta {
  version: string;
  license: string;
  source_url: string;
  generated_at: string;
  mode: "export" | "serve" | "watch";
  title: string;
  timezone: string;
  week_start: string;
  bucket_seconds: number;
  price_table_version: string;
  currency: Currency;
  first?: string;
  last?: string;
  project_names: string;
  anonymized?: boolean;
  offline: boolean;
}

export interface Tool {
  id: string;
  short: string;
  name: string;
  vendor: string;
  icon: string;
  docs_url: string;
  upstream_url: string;
  capabilities: string[];
  notice?: string;
  empty_states: Record<string, string>;
  color: string;
  available: boolean;
}

export interface TokenTotals {
  in: number;
  out: number;
  cr: number;
  cw5: number;
  cw1h: number;
  rs: number;
}

export interface Session {
  id: string;
  tool: string;
  proj: string;
  start: string;
  end: string;
  events: number;
  models: string[];
  subagents?: number;
  tokens: TokenTotals;
  cost: number;
  unpriced?: number;
  ctx?: number;
}

export interface SourceStats {
  files_seen: number;
  files_changed: number;
  skipped?: Record<string, number>;
}

export interface SourceOut {
  id: string;
  tool: string;
  kind: string;
  origin: string;
  status: string;
  format?: string;
  tool_version?: string;
  last_seen?: string;
  detail?: string;
  events: number;
  last_stats: SourceStats;
  total_stats: SourceStats;
  path_hint?: string;
}

export interface PriceEntry {
  input: string;
  output: string;
  layer: string;
  source_url?: string;
}

export interface ModelOut {
  provider: string;
  model: string;
  tool: string;
  events: number;
  unpriced_events: number;
  partial_events: number;
  billable: boolean;
  entry?: PriceEntry;
}

export interface LayerInfo {
  name: string;
  source: string;
  retrieved_at?: string;
  entries: number;
}

export interface PublishedStatus {
  version: string;
  source: string;
  downloaded_at?: string;
  last_attempt?: string;
  last_error?: string;
}

export interface Payload {
  meta: Meta;
  tools: Tool[];
  dims: { tool: string[]; provider: string[]; model: string[]; project: { id: string; name: string }[] };
  rollups: { cols: string[]; rows: number[][] };
  sessions: Session[];
  sources: SourceOut[];
  models: ModelOut[];
  prices: { version: string; layers: LayerInfo[]; published: PublishedStatus; entries: number };
}

// Metrics summed over rollup rows.
export interface Metrics {
  ev: number;
  in: number;
  out: number;
  cr: number;
  cw5: number;
  cw1h: number;
  rs: number;
  ws: number;
  cost: number;
  unk: number;
  part: number;
}

export interface Row extends Metrics {
  t: number;
  tool: string;
  prov: string;
  model: string;
  proj: string;
}

export interface Status {
  mode: string;
  running: boolean;
  refresh_interval_seconds: number;
  last_snapshot?: { id: number; started_at?: string; finished_at?: string; events_new?: number; skipped?: number };
  next_collection?: string;
}

export type Dim = "tool" | "provider" | "model" | "project";
export type Gran = "hour" | "day" | "week" | "month";
