// SPDX-License-Identifier: GPL-3.0-only
// DOM and formatting helpers. The UI never uses innerHTML with data and never
// sets style attributes (CSP without 'unsafe-inline'): styles go through CSSOM.

import type { Currency } from "./types";

const SVGNS = "http://www.w3.org/2000/svg";

export type Child = Node | string | number | null | undefined | false | Child[];
export type Attrs = Record<string, unknown> | null;

function applyAttrs<E extends Element>(el: E, attrs: Attrs): E {
  if (!attrs) return el;
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") el.setAttribute("class", String(v));
    else if (k === "text") el.textContent = String(v);
    else if (k === "css") {
      for (const [p, val] of Object.entries(v as Record<string, string>)) (el as unknown as HTMLElement).style.setProperty(p, val);
    } else if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2), v as EventListener);
    else if (v === true) el.setAttribute(k, "");
    else el.setAttribute(k, String(v));
  }
  return el;
}

function appendAll<E extends Element>(el: E, children: Child[]): E {
  for (const c of (children as unknown[]).flat(Infinity) as Child[]) {
    if (c === undefined || c === null || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

// h creates an HTML element.
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, attrs?: Attrs, ...children: Child[]): HTMLElementTagNameMap[K] {
  return appendAll(applyAttrs(document.createElement(tag), attrs ?? null), children);
}

// s creates an SVG element.
export function s(tag: string, attrs?: Attrs, ...children: Child[]): SVGElement {
  return appendAll(applyAttrs(document.createElementNS(SVGNS, tag) as SVGElement, attrs ?? null), children);
}

export function clear<E extends Element>(el: E): E {
  while (el.firstChild) el.removeChild(el.firstChild);
  return el;
}

// Icons drawn for seetok (24x24 stroke paths). No vendor logos.
export const ICONS: Record<string, string> = {
  overview: "M3 13h8V3H3zM13 21h8V11h-8zM3 21h8v-6H3zM13 3v6h8V3z",
  timeline: "M3 3v18h18M7 15l4-4 3 3 5-6",
  tools: "M14.7 6.3a4 4 0 0 0-5.4 5.4L3 18l3 3 6.3-6.3a4 4 0 0 0 5.4-5.4l-2.5 2.5-2.4-.6-.6-2.4z",
  providers: "M4 7h16M4 12h16M4 17h16M8 4v16",
  models: "M12 2 3 7l9 5 9-5zM3 17l9 5 9-5M3 12l9 5 9-5",
  projects: "M3 6h6l2 2h10v11H3z",
  sessions: "M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01",
  sources: "M12 3c5 0 9 1.3 9 3s-4 3-9 3-9-1.3-9-3 4-3 9-3zM3 6v12c0 1.7 4 3 9 3s9-1.3 9-3V6M3 12c0 1.7 4 3 9 3s9-1.3 9-3",
  about: "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM12 16v-4M12 8h.01",
  refresh: "M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5",
  theme: "M12 3a9 9 0 1 0 9 9 7 7 0 0 1-9-9z",
  download: "M12 3v12M7 10l5 5 5-5M5 21h14",
  table: "M3 4h18v16H3zM3 10h18M3 15h18M9 4v16",
  chart: "M4 20V10M10 20V4M16 20v-7M22 20H2",
  info: "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM12 16v-4M12 8h.01",
  warn: "M12 3 2 20h20zM12 10v4M12 17h.01",
  keyboard: "M3 6h18v12H3zM7 10h.01M11 10h.01M15 10h.01M7 14h10",
  lock: "M6 11h12v10H6zM8 11V7a4 4 0 0 1 8 0v4",
};

export function icon(name: string, path?: string): SVGElement {
  const d = path || ICONS[name] || ICONS.info;
  return s("svg", { viewBox: "0 0 24 24", "aria-hidden": "true", focusable: "false" }, s("path", { d }));
}

const nfInt = new Intl.NumberFormat("en-US");
const nfCompact = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
const nfPct = new Intl.NumberFormat("en-US", { style: "percent", maximumFractionDigits: 1 });

export const fmtInt = (n: number): string => nfInt.format(n || 0);
export const fmtCompact = (n: number): string => (Math.abs(n || 0) < 10000 ? nfInt.format(Math.round(n || 0)) : nfCompact.format(n));
export const fmtPct = (x: number): string => nfPct.format(x || 0);

// count formats "1 model call" / "3 model calls".
export function count(n: number, singular: string, plural?: string): string {
  return `${fmtInt(n)} ${n === 1 ? singular : plural ?? singular + "s"}`;
}

// Money: costs are integer pico-USD; display = pico / 1e12 * rate, rounded by
// Intl to the currency's minor unit.
export interface Money {
  (pico: number): string;
  code: string;
  rate: number;
}

export function moneyFormatter(cur: Currency | undefined): Money {
  const code = cur && !cur.missing && cur.per_usd ? cur.code : "USD";
  const rate = code === "USD" ? 1 : Number(cur?.per_usd);
  const nf = new Intl.NumberFormat("en-US", { style: "currency", currency: code, minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const small = new Intl.NumberFormat("en-US", { style: "currency", currency: code, minimumFractionDigits: 4, maximumFractionDigits: 4 });
  const f = ((pico: number) => {
    const v = ((pico || 0) / 1e12) * rate;
    return v !== 0 && Math.abs(v) < 0.01 ? small.format(v) : nf.format(v);
  }) as Money;
  f.code = code;
  f.rate = rate;
  return f;
}

export function fmtDuration(ms: number): string {
  const m = Math.round(ms / 60000);
  if (m < 1) return "<1 min";
  if (m < 60) return m + " min";
  return Math.floor(m / 60) + " h " + (m % 60) + " min";
}

// fmtCountdown formats the time left until a moment: "42 s", "4 min 05 s",
// "1 h 05 min".
export function fmtCountdown(ms: number): string {
  const sec = Math.max(0, Math.ceil(ms / 1000));
  if (sec < 60) return sec + " s";
  const m = Math.floor(sec / 60);
  if (m < 60) return m + " min " + String(sec % 60).padStart(2, "0") + " s";
  return Math.floor(m / 60) + " h " + String(m % 60).padStart(2, "0") + " min";
}

// fmtStamp formats a moment as "Dec 7, 10:32:05 PM" (browser time zone).
export function fmtStamp(iso: string): string {
  return new Date(iso).toLocaleString("en-US", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit" });
}

export function fmtAgo(date: string | undefined): string {
  if (!date) return "never";
  const sec = Math.max(0, Math.round((Date.now() - new Date(date).getTime()) / 1000));
  if (sec < 60) return sec + " s ago";
  if (sec < 3600) return Math.round(sec / 60) + " min ago";
  if (sec < 86400) return Math.round(sec / 3600) + " h ago";
  return Math.round(sec / 86400) + " d ago";
}

export function validDate(iso: string | undefined): boolean {
  return !!iso && !iso.startsWith("0001");
}

// Browser storage can be missing or throw (private mode, blocked site data).
export function storageGet(area: "local" | "session", k: string): string | null {
  try {
    return (area === "local" ? window.localStorage : window.sessionStorage).getItem(k);
  } catch {
    return null;
  }
}
export function storageSet(area: "local" | "session", k: string, v: string): void {
  try {
    (area === "local" ? window.localStorage : window.sessionStorage).setItem(k, v);
  } catch {
    /* private mode */
  }
}

export function download(name: string, text: string, type: string): void {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = h("a", { href: url, download: name });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

let snackTimer = 0;
export function snackbar(msg: string): void {
  document.querySelectorAll(".snackbar").forEach((e) => e.remove());
  const el = h("div", { class: "snackbar", role: "status" }, msg);
  document.body.append(el);
  clearTimeout(snackTimer);
  snackTimer = window.setTimeout(() => el.remove(), 5000);
}

let tipEl: HTMLDivElement | null = null;
export function showTip(evt: Event, text: string): void {
  if (!tipEl) {
    tipEl = h("div", { class: "tooltip", role: "tooltip" });
    document.body.append(tipEl);
  }
  tipEl.textContent = text;
  let x: number;
  let y: number;
  if (evt instanceof MouseEvent && evt.type !== "focus") {
    x = evt.clientX;
    y = evt.clientY;
  } else {
    const r = (evt.target as Element).getBoundingClientRect();
    x = r.left + r.width / 2;
    y = r.top;
  }
  tipEl.style.left = Math.min(window.innerWidth - 290, x + 12) + "px";
  tipEl.style.top = Math.max(4, y - 40) + "px";
  tipEl.hidden = false;
}
export function hideTip(): void {
  if (tipEl) tipEl.hidden = true;
}

export function cssVar(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}
