// SPDX-License-Identifier: GPL-3.0-only
// Top-N horizontal bars, ranked tables per dimension with drill-down, heatmap.

import { h, fmtCompact, fmtInt } from "../dom";
import { WEEKDAYS, dataTable, hbarChart, heatmap, sparkline, type Column } from "../charts";
import { badge, card, emptyState } from "../components";
import { S, DIMS, breakdown, colorFor, dimLabel, heat, series, totalTokens, type Item } from "../state";
import type { Dim, Metrics } from "../types";
import { registerWidget } from "./registry";
import { update } from "../shell";

function drill(dim: Dim, key: string): void {
  S.filters[dim] = [key];
  S.view = "overview";
  update();
}

export function costCell(m: Metrics): HTMLElement {
  if (!m.cost && m.unk) return h("span", { class: "muted" }, "price unknown");
  return h("span", null, (m.part ? "≥ " : "") + S.money(m.cost), m.unk ? h("span", { class: "muted" }, ` +${fmtInt(m.unk)} unpriced`) : null);
}

registerWidget({
  id: "top",
  title: "Top",
  render(opts) {
    const dim = (opts.dim as Dim) || "model";
    const items = breakdown(dim).slice(0, Number(opts.limit) || 8);
    const title = "Top " + DIMS[dim].toLowerCase() + "s";
    if (!items.length) return card(title, emptyState("Nothing here yet", "No data in the selected period."));
    const bars = items.map((it, i) => ({
      label: dimLabel(dim, it.key), value: it.total, color: colorFor(dim, it.key, i),
      sub: (it.part ? "≥ " : "") + S.money(it.cost) + (it.unk ? ` (${fmtInt(it.unk)} unpriced calls)` : ""),
    }));
    return card(title + " by tokens", () => hbarChart({ items: bars, fmt: fmtCompact, title, desc: `${title} ranked by total tokens.` }), {
      table: () => dataTable({ cols: [{ label: DIMS[dim], get: (r) => r.label }, { label: "Tokens", num: true, get: (r) => r.value, fmt: fmtInt }, { label: "Cost", get: (r) => r.sub }], rows: bars }),
    });
  },
});

registerWidget({
  id: "ranking",
  title: "Ranking",
  render(opts) {
    const dim = (opts.dim as Dim) || "tool";
    const se = series("day", dim);
    const cols: Column<Item>[] = [
      { label: DIMS[dim], get: (r) => dimLabel(dim, r.key), render: (r) => h("span", null, dimLabel(dim, r.key),
        dim === "tool" && S.tools[r.key] && !S.tools[r.key].available ? h("span", null, " ", badge("not available in this build", "warn")) : null) },
      { label: "Tokens", num: true, get: (r) => r.total, fmt: fmtInt },
      { label: "Input", num: true, get: (r) => r.in, fmt: fmtCompact },
      { label: "Output", num: true, get: (r) => r.out, fmt: fmtCompact },
      { label: "Cache read", num: true, get: (r) => r.cr, fmt: fmtCompact },
      { label: "Cache write", num: true, get: (r) => r.cw5 + r.cw1h, fmt: fmtCompact },
      { label: "Reasoning", num: true, get: (r) => r.rs, fmt: fmtCompact },
      { label: "Calls", num: true, get: (r) => r.ev, fmt: fmtInt },
      { label: `Cost (${S.money.code})`, num: true, get: (r) => r.cost, render: costCell },
      { label: "Trend", sortable: false, get: () => 0, render: (r) => sparkline(se.keys.map((k) => totalTokens(se.get(k, r.key))), colorFor(dim, r.key, 0)) },
    ];
    return card(DIMS[dim] + "s", dataTable({ cols, rows: breakdown(dim), sort: 1, onRow: (r) => drill(dim, r.key), caption: DIMS[dim] + " ranking", empty: "No data in the selected period." }));
  },
});

registerWidget({
  id: "heatmap",
  title: "Activity by hour",
  render() {
    const m = heat();
    const rows: { d: number; hh: number; v: number }[] = [];
    m.forEach((r, d) => r.forEach((v, hh) => { if (v) rows.push({ d, hh, v }); }));
    return card(this.title, () => heatmap({ matrix: m, title: this.title, desc: "Model calls by weekday and hour of day." }), {
      table: () => dataTable({ cols: [{ label: "Weekday", get: (r) => r.d, render: (r) => WEEKDAYS[r.d] }, { label: "Hour", num: true, get: (r) => r.hh },
        { label: "Calls", num: true, get: (r) => r.v, fmt: fmtInt }], rows, sort: 2 }),
    });
  },
});
