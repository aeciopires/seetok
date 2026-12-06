// SPDX-License-Identifier: GPL-3.0-only
// seetok's own SVG chart renderer: stacked bars, lines, horizontal bars,
// heatmap and sparklines. Every chart has role="img" with <title>/<desc>,
// focusable marks with tooltips, and a "view as table" alternative.

import { h, s, clear, hideTip, showTip, fmtInt, cssVar, type Child } from "./dom";
import { S } from "./state";

const W = 800;

export interface ChartSeries {
  name: string;
  color: string;
  values: number[];
}
export type Fmt = (v: number) => string;

function niceMax(v: number): number {
  if (v <= 0) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

function chartSvg(title: string, desc: string, height: number): SVGElement {
  const id = "c" + Math.random().toString(36).slice(2, 9);
  return s("svg", { viewBox: `0 0 ${W} ${height}`, role: "img", "aria-labelledby": `${id}t ${id}d` },
    s("title", { id: id + "t" }, title), s("desc", { id: id + "d" }, desc));
}

function yAxis(svg: SVGElement, max: number, fmt: Fmt, top: number, bottom: number, left: number): void {
  const g = s("g", { class: "axis" });
  const grid = s("g", { class: "grid" });
  for (let i = 0; i <= 4; i++) {
    const y = bottom - ((bottom - top) * i) / 4;
    grid.append(s("line", { x1: left, x2: W - 8, y1: y, y2: y }));
    g.append(s("text", { x: left - 6, y: y + 4, "text-anchor": "end" }, fmt((max * i) / 4)));
  }
  svg.append(grid, g);
}

function xLabels(svg: SVGElement, labels: string[], x0: number, step: number, bottom: number): void {
  const g = s("g", { class: "axis" });
  const every = Math.max(1, Math.ceil(labels.length / 10));
  labels.forEach((l, i) => {
    if (i % every === 0) g.append(s("text", { x: x0 + step * i + step / 2, y: bottom + 16, "text-anchor": "middle" }, l));
  });
  svg.append(g);
}

function attachTip(el: SVGElement, text: string): void {
  el.setAttribute("tabindex", "0");
  el.setAttribute("aria-label", text.replace(/\n/g, ", "));
  el.addEventListener("mousemove", (e) => showTip(e, text));
  el.addEventListener("mouseleave", hideTip);
  el.addEventListener("focus", (e) => showTip(e, text));
  el.addEventListener("blur", hideTip);
}

function legend(items: [string, string][]): HTMLElement {
  return h("div", { class: "legend" }, items.map(([name, color]) => h("span", null, h("i", { css: { background: color } }), name)));
}

export interface BarOpts {
  labels: string[];
  series: ChartSeries[];
  fmt: Fmt;
  title: string;
  desc: string;
}

export function barChart(o: BarOpts): HTMLElement {
  const H = 260, top = 10, bottom = H - 28, left = 64;
  const n = o.labels.length;
  const totals = o.labels.map((_, i) => o.series.reduce((a, se) => a + (se.values[i] || 0), 0));
  const max = niceMax(Math.max(0, ...totals));
  const svg = chartSvg(o.title, o.desc, H);
  yAxis(svg, max, o.fmt, top, bottom, left);
  const step = (W - 8 - left) / Math.max(1, n);
  const bw = Math.max(1, Math.min(48, step * 0.72));
  const marks = s("g");
  for (let i = 0; i < n; i++) {
    let acc = 0;
    for (const se of o.series) {
      const v = se.values[i] || 0;
      if (v <= 0) continue;
      const y1 = bottom - ((acc + v) / max) * (bottom - top);
      const y0 = bottom - (acc / max) * (bottom - top);
      const r = s("rect", { class: "mark", x: left + step * i + (step - bw) / 2, y: y1, width: bw, height: Math.max(0.5, y0 - y1), fill: se.color, rx: 2 });
      attachTip(r, `${o.labels[i]}\n${se.name}: ${o.fmt(v)}`);
      marks.append(r);
      acc += v;
    }
  }
  svg.append(marks);
  xLabels(svg, o.labels, left, step, bottom);
  return h("div", { class: "chart" }, svg, o.series.length > 1 ? legend(o.series.map((x) => [x.name, x.color])) : null);
}

export function lineChart(o: BarOpts): HTMLElement {
  const H = 260, top = 10, bottom = H - 28, left = 64;
  const n = o.labels.length;
  const max = niceMax(Math.max(0, ...o.series.flatMap((x) => x.values)));
  const svg = chartSvg(o.title, o.desc, H);
  yAxis(svg, max, o.fmt, top, bottom, left);
  const step = (W - 8 - left) / Math.max(1, n);
  for (const se of o.series) {
    const pts = se.values.map((v, i): [number, number] => [left + step * i + step / 2, bottom - (v / max) * (bottom - top)]);
    svg.append(s("path", { class: "line", stroke: se.color, d: pts.map((p, i) => (i ? "L" : "M") + p[0].toFixed(1) + " " + p[1].toFixed(1)).join("") }));
    const every = Math.max(1, Math.ceil(n / 60));
    pts.forEach((p, i) => {
      if (i % every && i !== n - 1) return;
      const c = s("circle", { class: "mark", cx: p[0], cy: p[1], r: 3.5, fill: se.color });
      attachTip(c, `${o.labels[i]}\n${se.name}: ${o.fmt(se.values[i])}`);
      svg.append(c);
    });
  }
  xLabels(svg, o.labels, left, step, bottom);
  return h("div", { class: "chart" }, svg, o.series.length > 1 ? legend(o.series.map((x) => [x.name, x.color])) : null);
}

export interface HBarItem {
  label: string;
  value: number;
  color: string;
  sub?: string;
}

export function hbarChart(o: { items: HBarItem[]; fmt: Fmt; title: string; desc: string }): HTMLElement {
  const rowH = 30, left = 170, H = Math.max(40, o.items.length * rowH + 8);
  const max = niceMax(Math.max(0, ...o.items.map((x) => x.value)));
  const svg = chartSvg(o.title, o.desc, H);
  const g = s("g", { class: "axis" });
  o.items.forEach((it, i) => {
    const y = 4 + i * rowH;
    g.append(s("text", { x: left - 8, y: y + 18, "text-anchor": "end" }, it.label.length > 24 ? it.label.slice(0, 23) + "…" : it.label));
    const w = Math.max(1, (it.value / max) * (W - left - 110));
    const r = s("rect", { class: "mark", x: left, y: y + 4, width: w, height: rowH - 10, fill: it.color, rx: 3 });
    attachTip(r, `${it.label}\n${o.fmt(it.value)}${it.sub ? "\n" + it.sub : ""}`);
    svg.append(r);
    g.append(s("text", { x: left + w + 6, y: y + 18 }, o.fmt(it.value)));
  });
  svg.append(g);
  return h("div", { class: "chart" }, svg);
}

export const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

export function heatmap(o: { matrix: number[][]; title: string; desc: string }): HTMLElement {
  const left = 44, top = 18, cw = (W - left - 8) / 24, ch = 26, H = top + 7 * ch + 6;
  const svg = chartSvg(o.title, o.desc, H);
  const max = Math.max(1, ...o.matrix.flat());
  const order = [...Array(7).keys()].map((i) => (i + S.weekStart) % 7);
  const g = s("g", { class: "axis" });
  for (let hh = 0; hh < 24; hh += 3) g.append(s("text", { x: left + cw * hh + cw / 2, y: 12, "text-anchor": "middle" }, String(hh).padStart(2, "0")));
  const color = cssVar("--md-sys-color-primary");
  order.forEach((d, row) => {
    g.append(s("text", { x: left - 6, y: top + row * ch + ch / 2 + 4, "text-anchor": "end" }, WEEKDAYS[d]));
    for (let hh = 0; hh < 24; hh++) {
      const v = o.matrix[d][hh];
      const r = s("rect", { class: "mark heat-cell", x: left + cw * hh, y: top + row * ch, width: cw, height: ch, rx: 3, fill: color,
        "fill-opacity": v ? (0.15 + 0.85 * (v / max)).toFixed(3) : 0.04 });
      attachTip(r, `${WEEKDAYS[d]} ${String(hh).padStart(2, "0")}:00\n${fmtInt(v)} model calls`);
      svg.append(r);
    }
  });
  svg.append(g);
  return h("div", { class: "chart" }, svg);
}

export function sparkline(values: number[], color: string): SVGElement {
  const H = 28, n = values.length;
  const max = Math.max(1, ...values);
  const svg = s("svg", { class: "spark", viewBox: `0 0 100 ${H}`, preserveAspectRatio: "none", "aria-hidden": "true" });
  if (n < 2) return svg;
  const d = values.map((v, i) => (i ? "L" : "M") + ((i / (n - 1)) * 100).toFixed(2) + " " + (H - 2 - (v / max) * (H - 4)).toFixed(2)).join("");
  svg.append(s("path", { d, fill: "none", stroke: color, "stroke-width": 1.5, "vector-effect": "non-scaling-stroke" }));
  return svg;
}

export interface Column<T> {
  label: string;
  num?: boolean;
  sortable?: boolean;
  get(row: T): number | string;
  fmt?: (v: number) => string;
  render?: (row: T) => Child;
}

export function dataTable<T>(o: { cols: Column<T>[]; rows: T[]; sort?: number; pageSize?: number; onRow?: (row: T) => void; caption?: string; empty?: string }): HTMLElement {
  const st = { sort: o.sort ?? null as number | null, dir: -1, page: 0 };
  const size = o.pageSize ?? 0;
  const wrap = h("div", { class: "table-wrap" });
  const render = (): void => {
    clear(wrap);
    let rows = o.rows.slice();
    if (st.sort !== null) {
      const c = o.cols[st.sort];
      rows.sort((a, b) => {
        const x = c.get(a), y = c.get(b);
        return (x < y ? -1 : x > y ? 1 : 0) * st.dir;
      });
    }
    const total = rows.length;
    if (size) rows = rows.slice(st.page * size, (st.page + 1) * size);
    const thead = h("tr", null, o.cols.map((c, i) =>
      h("th", { class: c.num ? "num" : "", scope: "col", "aria-sort": st.sort === i ? (st.dir > 0 ? "ascending" : "descending") : null },
        c.sortable === false ? c.label : h("button", { onclick: () => { st.dir = st.sort === i ? -st.dir : -1; st.sort = i; render(); } }, c.label))));
    const tbody = h("tbody", null, rows.map((r) => {
      const tr = h("tr", { class: o.onRow ? "clickable" : "" }, o.cols.map((c) => {
        const v = c.render ? c.render(r) : c.fmt ? c.fmt(c.get(r) as number) : c.get(r);
        return h("td", { class: c.num ? "num" : "" }, v);
      }));
      if (o.onRow) {
        const on = o.onRow;
        tr.tabIndex = 0;
        tr.addEventListener("click", () => on(r));
        tr.addEventListener("keydown", (e) => { if (e.key === "Enter") on(r); });
      }
      return tr;
    }));
    wrap.append(h("table", { class: "data" }, o.caption ? h("caption", { class: "visually-hidden" }, o.caption) : null, h("thead", null, thead), tbody));
    if (!total) wrap.append(h("p", { class: "muted" }, o.empty ?? "No data."));
    if (size && total > size) {
      const pages = Math.ceil(total / size);
      wrap.append(h("div", { class: "pager" },
        h("span", { class: "muted" }, `${st.page * size + 1}–${Math.min(total, (st.page + 1) * size)} of ${fmtInt(total)}`),
        h("button", { class: "btn text", disabled: st.page === 0, onclick: () => { st.page--; render(); } }, "Previous"),
        h("button", { class: "btn text", disabled: st.page >= pages - 1, onclick: () => { st.page++; render(); } }, "Next")));
    }
  };
  render();
  return wrap;
}
