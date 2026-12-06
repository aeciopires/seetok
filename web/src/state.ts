// SPDX-License-Identifier: GPL-3.0-only
// Client-side data model: the payload, the filter state kept in the URL
// fragment, timezone-aware bucketing and aggregation (memoized).

import { moneyFormatter, cssVar, type Money } from "./dom";
import type { Dim, Gran, Metrics, Payload, Row, Session, Tool } from "./types";

export interface Filters {
  preset: string;
  from: string;
  to: string;
  tool: string[];
  provider: string[];
  model: string[];
  project: string[];
  gran: Gran;
  group: Dim | "";
}

interface State {
  data: Payload;
  view: string;
  filters: Filters;
  tz: string | undefined;
  weekStart: number;
  money: Money;
  rows: Row[];
  projectNames: Record<string, string>;
  tools: Record<string, Tool>;
  cache: Map<string, unknown>;
}

export const S: State = {
  data: undefined as unknown as Payload,
  view: "overview",
  filters: { preset: "30d", from: "", to: "", tool: [], provider: [], model: [], project: [], gran: "day", group: "" },
  tz: undefined,
  weekStart: 1,
  money: moneyFormatter(undefined),
  rows: [],
  projectNames: {},
  tools: {},
  cache: new Map(),
};

export const PRESETS: [string, string][] = [["today", "Today"], ["7d", "7 d"], ["30d", "30 d"], ["month", "This month"], ["lastmonth", "Last month"], ["all", "All"], ["custom", "Custom"]];
export const GRANS: [Gran, string][] = [["hour", "Hour"], ["day", "Day"], ["week", "Week"], ["month", "Month"]];
export const DIMS: Record<Dim, string> = { tool: "Tool", provider: "Provider", model: "Model", project: "Project" };
const LIST_KEYS = ["tool", "provider", "model", "project"] as const;

// ---- URL fragment state (Back/Forward and reload keep it)
export function readHash(): void {
  const p = new URLSearchParams(location.hash.slice(1));
  const f = S.filters;
  S.view = p.get("v") || S.view;
  f.preset = p.get("p") || f.preset;
  f.from = p.get("from") || "";
  f.to = p.get("to") || "";
  for (const k of LIST_KEYS) f[k] = p.get(k) ? (p.get(k) as string).split(",") : [];
  f.gran = (p.get("g") as Gran) || f.gran;
  f.group = (p.get("gb") as Dim) || "";
}

export function writeHash(replace: boolean): void {
  const p = new URLSearchParams();
  const f = S.filters;
  p.set("v", S.view);
  p.set("p", f.preset);
  if (f.preset === "custom") {
    if (f.from) p.set("from", f.from);
    if (f.to) p.set("to", f.to);
  }
  for (const k of LIST_KEYS) if (f[k].length) p.set(k, f[k].join(","));
  p.set("g", f.gran);
  if (f.group) p.set("gb", f.group);
  const hash = "#" + p.toString();
  if (hash !== location.hash) {
    if (replace) history.replaceState(null, "", hash);
    else history.pushState(null, "", hash);
  }
}

// ---- Timezone helpers
interface Parts {
  y: number;
  m: number;
  d: number;
  h: number;
  min: number;
  wd: number;
}
let dtf: Intl.DateTimeFormat | null = null;
const WD: Record<string, number> = { Sun: 0, Mon: 1, Tue: 2, Wed: 3, Thu: 4, Fri: 5, Sat: 6 };
const partsCache = new Map<number, Parts>();

// parts returns the local calendar fields of a unix-seconds instant.
export function parts(sec: number): Parts {
  const hit = partsCache.get(sec);
  if (hit) return hit;
  if (!dtf) {
    dtf = new Intl.DateTimeFormat("en-US", {
      timeZone: S.tz, hourCycle: "h23", year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", weekday: "short",
    });
  }
  const o: Record<string, string> = {};
  for (const p of dtf.formatToParts(new Date(sec * 1000))) o[p.type] = p.value;
  const v: Parts = { y: +o.year, m: +o.month, d: +o.day, h: +o.hour % 24, min: +o.minute, wd: WD[o.weekday] ?? 0 };
  if (partsCache.size > 200000) partsCache.clear();
  partsCache.set(sec, v);
  return v;
}

function ymd(y: number, m: number, d: number): [number, number, number] {
  const t = new Date(Date.UTC(y, m - 1, d));
  return [t.getUTCFullYear(), t.getUTCMonth() + 1, t.getUTCDate()];
}

// zonedToEpoch converts a local wall time in S.tz to unix milliseconds.
function zonedToEpoch(y: number, m: number, d: number, hh = 0): number {
  let guess = Date.UTC(y, m - 1, d, hh);
  for (let i = 0; i < 3; i++) {
    const p = parts(Math.floor(guess / 1000));
    const diff = Date.UTC(p.y, p.m - 1, p.d, p.h, p.min) - Date.UTC(y, m - 1, d, hh);
    if (diff === 0) break;
    guess -= diff;
  }
  return guess;
}

const pad = (n: number): string => String(n).padStart(2, "0");

// bucketKey returns a sortable key of the period containing sec.
export function bucketKey(sec: number, gran: Gran): string {
  const p = parts(sec);
  switch (gran) {
    case "hour":
      return `${p.y}-${pad(p.m)}-${pad(p.d)} ${pad(p.h)}:00`;
    case "month":
      return `${p.y}-${pad(p.m)}`;
    case "week": {
      const [y, m, d] = ymd(p.y, p.m, p.d - ((p.wd - S.weekStart + 7) % 7));
      return `${y}-${pad(m)}-${pad(d)}`;
    }
    default:
      return `${p.y}-${pad(p.m)}-${pad(p.d)}`;
  }
}

// keyRange lists every key between two keys (gap filling for day/week/month).
function keyRange(first: string | undefined, last: string | undefined, gran: Gran): string[] | null {
  if (!first || !last || gran === "hour") return null;
  const out: string[] = [];
  let [y, m, d] = first.split("-").map(Number);
  d = d || 1;
  for (let i = 0; i < 5000; i++) {
    const k = gran === "month" ? `${y}-${pad(m)}` : `${y}-${pad(m)}-${pad(d)}`;
    out.push(k);
    if (k >= last) break;
    if (gran === "month") {
      m++;
      if (m > 12) {
        m = 1;
        y++;
      }
    } else [y, m, d] = ymd(y, m, d + (gran === "week" ? 7 : 1));
  }
  return out;
}

function keyLabel(key: string, gran: Gran): string {
  const [date, time] = key.split(" ");
  const [y, m, d] = date.split("-").map(Number);
  const mon = new Date(Date.UTC(y, m - 1, d || 1)).toLocaleString("en-US", { month: "short", timeZone: "UTC" });
  if (gran === "month") return `${mon} ${y}`;
  if (gran === "hour") return `${mon} ${d} ${time}`;
  return `${mon} ${d}`;
}

// range returns [from, to) in unix ms for the selected preset.
export function range(): [number, number] {
  const f = S.filters;
  const now = parts(Math.floor(Date.now() / 1000));
  const day = (y: number, m: number, d: number): number => zonedToEpoch(...ymd(y, m, d));
  switch (f.preset) {
    case "today":
      return [day(now.y, now.m, now.d), day(now.y, now.m, now.d + 1)];
    case "7d":
      return [day(now.y, now.m, now.d - 6), day(now.y, now.m, now.d + 1)];
    case "30d":
      return [day(now.y, now.m, now.d - 29), day(now.y, now.m, now.d + 1)];
    case "month":
      return [zonedToEpoch(now.y, now.m, 1), zonedToEpoch(...ymd(now.y, now.m + 1, 1))];
    case "lastmonth":
      return [zonedToEpoch(...ymd(now.y, now.m - 1, 1)), zonedToEpoch(now.y, now.m, 1)];
    case "custom": {
      const a = f.from ? f.from.split("-").map(Number) : null;
      const b = f.to ? f.to.split("-").map(Number) : null;
      return [a ? day(a[0], a[1], a[2]) : -Infinity, b ? day(b[0], b[1], b[2] + 1) : Infinity];
    }
    default:
      return [-Infinity, Infinity];
  }
}

// ---- Data
function decodeRows(d: Payload): Row[] {
  const ix: Record<string, number> = Object.fromEntries(d.rollups.cols.map((c, i) => [c, i]));
  return d.rollups.rows.map((r) => ({
    t: r[ix.t], tool: d.dims.tool[r[ix.tool]], prov: d.dims.provider[r[ix.prov]], model: d.dims.model[r[ix.model]],
    proj: d.dims.project[r[ix.proj]]?.id ?? "", ev: r[ix.ev], in: r[ix.in], out: r[ix.out], cr: r[ix.cr], cw5: r[ix.cw5],
    cw1h: r[ix.cw1h], rs: r[ix.rs], ws: r[ix.ws], cost: r[ix.cost], unk: r[ix.unk], part: r[ix.part],
  }));
}

export function setData(d: Payload): void {
  S.data = d;
  S.tz = d.meta.timezone && d.meta.timezone !== "Local" ? d.meta.timezone : undefined;
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: S.tz });
  } catch {
    S.tz = undefined;
  }
  dtf = null;
  partsCache.clear();
  S.weekStart = WD[(d.meta.week_start || "Monday").slice(0, 3)] ?? 1;
  S.money = moneyFormatter(d.meta.currency);
  S.rows = decodeRows(d);
  S.projectNames = Object.fromEntries(d.dims.project.map((p) => [p.id, p.name]));
  S.tools = Object.fromEntries(d.tools.map((t) => [t.id, t]));
  S.cache.clear();
}

export function dimLabel(dim: Dim | "session", key: string): string {
  if (dim === "tool") return S.tools[key]?.name || key;
  if (dim === "project") return S.projectNames[key] || "(unknown project)";
  return key || "(unknown)";
}

const CAT = ["--seetok-cat-1", "--seetok-cat-2", "--seetok-cat-3", "--seetok-cat-4", "--seetok-cat-5", "--seetok-cat-6", "--seetok-cat-7", "--seetok-cat-8"];
export const catColor = (i: number): string => cssVar(CAT[i % CAT.length]) || "#3d6ef5";
export const toolColor = (id: string): string => S.tools[id]?.color || "#8a8f98";
export const colorFor = (dim: Dim | "", key: string, i: number): string => (dim === "tool" ? toolColor(key) : catColor(i));

// ---- Aggregation (memoized per filter state)
function memo<T>(name: string, fn: () => T): T {
  const k = name + JSON.stringify([S.filters, S.data.meta.generated_at]);
  if (!S.cache.has(k)) S.cache.set(k, fn());
  return S.cache.get(k) as T;
}

export function filtered(): Row[] {
  return memo("rows", () => {
    const [from, to] = range();
    const f = S.filters;
    const set = (v: string[]): Set<string> | null => (v.length ? new Set(v) : null);
    const st = set(f.tool), sp = set(f.provider), sm = set(f.model), sj = set(f.project);
    return S.rows.filter((r) => {
      const ms = r.t * 1000;
      return ms >= from && ms < to && (!st || st.has(r.tool)) && (!sp || sp.has(r.prov)) && (!sm || sm.has(r.model)) && (!sj || sj.has(r.proj));
    });
  });
}

export const emptyMetrics = (): Metrics => ({ ev: 0, in: 0, out: 0, cr: 0, cw5: 0, cw1h: 0, rs: 0, ws: 0, cost: 0, unk: 0, part: 0 });
export function addMetrics(a: Metrics, r: Metrics): Metrics {
  for (const k of Object.keys(a) as (keyof Metrics)[]) a[k] += r[k] || 0;
  return a;
}
export const totalTokens = (m: Metrics): number => m.in + m.out + m.cr + m.cw5 + m.cw1h;
function rowDim(r: Row, dim: Dim): string {
  return dim === "provider" ? r.prov : dim === "project" ? r.proj : dim === "tool" ? r.tool : r.model;
}

export interface Summary extends Metrics {
  total: number;
  activeHours: number;
  sessions: number;
  cacheHit: number;
  burnTokens: number;
  burnCost: number;
}

export function summary(): Summary {
  return memo("summary", () => {
    const m = emptyMetrics();
    const hours = new Set<number>();
    for (const r of filtered()) {
      addMetrics(m, r);
      if (r.ev > 0) hours.add(Math.floor(r.t / 3600));
    }
    const tot = totalTokens(m);
    const den = m.in + m.cr + m.cw5 + m.cw1h;
    return {
      ...m, total: tot, activeHours: hours.size, sessions: sessions().length, cacheHit: den ? m.cr / den : 0,
      burnTokens: hours.size ? tot / hours.size : 0, burnCost: hours.size ? m.cost / hours.size : 0,
    };
  });
}

export interface Series {
  keys: string[];
  labels: string[];
  groups: string[];
  get(key: string, group: string): Metrics;
}

export function series(gran: Gran, groupDim: Dim | ""): Series {
  return memo("series" + gran + groupDim, () => {
    const map = new Map<string, Map<string, Metrics>>();
    const groups = new Map<string, number>();
    for (const r of filtered()) {
      const k = bucketKey(r.t, gran);
      const g = groupDim ? rowDim(r, groupDim) : "";
      let byG = map.get(k);
      if (!byG) map.set(k, (byG = new Map()));
      let m = byG.get(g);
      if (!m) byG.set(g, (m = emptyMetrics()));
      addMetrics(m, r);
      groups.set(g, (groups.get(g) ?? 0) + totalTokens(r));
    }
    let keys = [...map.keys()].sort();
    keys = keyRange(keys[0], keys[keys.length - 1], gran) ?? keys;
    const order = [...groups.entries()].sort((a, b) => b[1] - a[1]).map((e) => e[0]);
    return { keys, labels: keys.map((k) => keyLabel(k, gran)), groups: order, get: (k, g) => map.get(k)?.get(g) ?? emptyMetrics() };
  });
}

export interface Item extends Metrics {
  key: string;
  total: number;
  sessions: number;
}

export function breakdown(dim: Dim): Item[] {
  return memo("bd" + dim, () => {
    const acc = new Map<string, Metrics>();
    const sess = new Map<string, number>();
    for (const r of filtered()) {
      const k = rowDim(r, dim);
      let m = acc.get(k);
      if (!m) acc.set(k, (m = emptyMetrics()));
      addMetrics(m, r);
    }
    for (const se of sessions()) {
      const keys = dim === "tool" ? [se.tool] : dim === "project" ? [se.proj] : dim === "model" ? se.models : [];
      for (const k of keys) sess.set(k, (sess.get(k) ?? 0) + 1);
    }
    return [...acc.entries()]
      .map(([key, m]) => ({ key, ...m, total: totalTokens(m), sessions: sess.get(key) ?? 0 }))
      .sort((a, b) => b.total - a.total || b.cost - a.cost);
  });
}

export function sessions(): Session[] {
  return memo("sessions", () => {
    const [from, to] = range();
    const f = S.filters;
    return (S.data.sessions || []).filter((se) => {
      const st = Date.parse(se.start), en = Date.parse(se.end);
      return en >= from && st < to && (!f.tool.length || f.tool.includes(se.tool)) && (!f.project.length || f.project.includes(se.proj)) &&
        (!f.model.length || se.models.some((m) => f.model.includes(m)));
    });
  });
}

export function heat(): number[][] {
  return memo("heat", () => {
    const m = Array.from({ length: 7 }, () => new Array<number>(24).fill(0));
    for (const r of filtered()) {
      const p = parts(r.t);
      m[p.wd][p.h] += r.ev;
    }
    return m;
  });
}

// toolsInData returns the tools present in the data (or compiled in).
export function toolsInData(): Tool[] {
  const ids = new Set(S.rows.map((r) => r.tool));
  for (const se of S.data.sources || []) ids.add(se.tool);
  return S.data.tools.filter((t) => ids.has(t.id) || t.available);
}
