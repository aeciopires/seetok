// SPDX-License-Identifier: GPL-3.0-only
// Tokens over time (stacked by token type or by a dimension), cumulative cost,
// and the Timeline view.

import { h, fmtCompact, fmtInt } from "../dom";
import { barChart, dataTable, lineChart, type ChartSeries, type Fmt } from "../charts";
import { card, emptyState, segmented } from "../components";
import { S, DIMS, GRANS, catColor, colorFor, dimLabel, series, totalTokens } from "../state";
import type { Dim, Gran } from "../types";
import { registerWidget, renderWidget, toolsLacking } from "./registry";
import { update } from "../shell";

const TOKEN_TYPES: [string, string][] = [["in", "Input"], ["out", "Output"], ["cr", "Cache read"], ["cw", "Cache write"]];

interface SeriesData {
  labels: string[];
  series: ChartSeries[];
}

function tokenSeries(gran: Gran, groupDim: Dim | ""): SeriesData {
  const se = series(gran, groupDim);
  if (!groupDim) {
    return {
      labels: se.labels,
      series: TOKEN_TYPES.map(([k, name], i) => ({
        name, color: catColor(i),
        values: se.keys.map((key) => {
          const m = se.get(key, "");
          return k === "cw" ? m.cw5 + m.cw1h : m[k as "in" | "out" | "cr"];
        }),
      })),
    };
  }
  const top = se.groups.slice(0, 8);
  const rest = se.groups.slice(8);
  const out: ChartSeries[] = top.map((g, i) => ({ name: dimLabel(groupDim, g), color: colorFor(groupDim, g, i), values: se.keys.map((k) => totalTokens(se.get(k, g))) }));
  if (rest.length) out.push({ name: `Other (${rest.length})`, color: "#8a8f98", values: se.keys.map((k) => rest.reduce((a, g) => a + totalTokens(se.get(k, g)), 0)) });
  return { labels: se.labels, series: out };
}

function seriesTable(data: SeriesData, fmt: Fmt): HTMLElement {
  return dataTable<{ i: number }>({
    caption: "Values per period",
    cols: [{ label: "Period", get: (r) => r.i, render: (r) => data.labels[r.i] },
      ...data.series.map((se) => ({ label: se.name, num: true, get: (r: { i: number }) => se.values[r.i], fmt }))],
    rows: data.labels.map((_, i) => ({ i })),
    sort: 0,
  });
}

registerWidget({
  id: "tokens-over-time",
  title: "Tokens over time",
  render(opts) {
    const gran = (opts.gran as Gran) || S.filters.gran;
    const data = tokenSeries(gran, (opts.group as Dim) ?? "");
    if (!data.labels.length) return card(this.title, emptyState("No data in this period", "Choose a longer period, for example All."));
    return card(`${this.title} (${gran})`, () => barChart({ ...data, fmt: fmtCompact, title: this.title, desc: `Stacked bars of tokens per ${gran} by token type.` }),
      { table: () => seriesTable(data, fmtInt) });
  },
});

registerWidget({
  id: "cost-over-time",
  title: "Cumulative estimated cost",
  render(opts) {
    const gran = (opts.gran as Gran) || S.filters.gran;
    const se = series(gran, "");
    if (!se.keys.length) return card(this.title, emptyState("No data in this period", "Choose a longer period."));
    let acc = 0;
    const values = se.keys.map((k) => (acc += se.get(k, "").cost));
    const data: SeriesData = { labels: se.labels, series: [{ name: "Cost", color: catColor(2), values }] };
    const lacking = toolsLacking("billable");
    return card(`${this.title} (${S.money.code})`, () => h("div", null,
      lineChart({ ...data, fmt: S.money, title: this.title, desc: "Line of the cumulative estimated cost." }),
      lacking.length ? h("p", { class: "muted" }, "Cost not reported by " + lacking.join(", ") + ".") : null),
    { table: () => seriesTable(data, S.money) });
  },
});

registerWidget({
  id: "timeline",
  title: "Timeline",
  render() {
    const f = S.filters;
    const controls = h("div", { class: "filters" },
      segmented<Gran>(GRANS, f.gran, (v) => { f.gran = v; update(); }, "Granularity"),
      h("label", { class: "field" }, "Group by",
        h("select", { onchange: (e: Event) => { f.group = (e.target as HTMLSelectElement).value as Dim | ""; update(); } },
          h("option", { value: "" }, "Token type"),
          (Object.entries(DIMS) as [Dim, string][]).map(([k, l]) => h("option", { value: k, selected: f.group === k }, l)))));
    const data = tokenSeries(f.gran, f.group);
    const body = data.labels.length
      ? card("Tokens per " + f.gran, () => barChart({ ...data, fmt: fmtCompact, title: "Tokens per " + f.gran, desc: "Stacked bars." }), { table: () => seriesTable(data, fmtInt) })
      : card("Tokens", emptyState("No data in this period", "Choose a longer period, for example All."));
    return h("div", null, controls, body, h("div", { class: "row" }, renderWidget(["cost-over-time", { gran: f.gran }])));
  },
});
