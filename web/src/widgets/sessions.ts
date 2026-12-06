// SPDX-License-Identifier: GPL-3.0-only
// Sessions table and detail panel (no content: only metadata and totals).

import { h, fmtCompact, fmtDuration, fmtInt } from "../dom";
import { barChart, dataTable, type Column } from "../charts";
import { card, dialog } from "../components";
import { S, catColor, dimLabel, sessions } from "../state";
import { api } from "../api";
import type { Session } from "../types";
import { brickExtensions, registerWidget } from "./registry";

const sessionTotal = (se: Session): number => se.tokens.in + se.tokens.out + se.tokens.cr + se.tokens.cw5 + se.tokens.cw1h;

export function fmtTime(iso: string): string {
  return new Date(iso).toLocaleString("en-US", { timeZone: S.tz, dateStyle: "medium", timeStyle: "short" });
}

interface Detail {
  models?: { key: string; events: number; total_tokens: number; cost_pico: number; partial_events: number }[];
  hourly?: { start: string; total_tokens: number }[];
}

async function sessionDetail(se: Session): Promise<void> {
  const fields: [string, string][] = [
    ["Tool", dimLabel("tool", se.tool)], ["Project", dimLabel("project", se.proj)], ["Started", fmtTime(se.start)],
    ["Duration", fmtDuration(Date.parse(se.end) - Date.parse(se.start))], ["Model calls", fmtInt(se.events)],
    ["Subagent calls", fmtInt(se.subagents ?? 0)], ["Models", se.models.join(", ")], ["Tokens", fmtInt(sessionTotal(se))],
    ["Estimated cost", S.money(se.cost) + (se.unpriced ? ` (+${se.unpriced} unpriced calls)` : "")],
  ];
  for (const [tool, ext] of brickExtensions()) if (ext.sessionFields && tool === se.tool) fields.push(...ext.sessionFields(se));
  const body = h("div", null, h("dl", { class: "source-card" }, h("dl", null, fields.map(([k, v]) => [h("dt", null, k), h("dd", null, v)]))));
  dialog("Session", body);
  if (S.data.meta.mode === "export") return;
  try {
    const det = await api<Detail>("/api/v1/sessions/" + encodeURIComponent(se.id));
    body.append(h("h3", null, "Per model"), dataTable({
      cols: [{ label: "Model", get: (r) => r.key }, { label: "Calls", num: true, get: (r) => r.events, fmt: fmtInt },
        { label: "Tokens", num: true, get: (r) => r.total_tokens, fmt: fmtInt },
        { label: "Cost", num: true, get: (r) => r.cost_pico, render: (r) => (r.partial_events ? "≥ " : "") + S.money(r.cost_pico) }],
      rows: det.models ?? [], sort: 2,
    }));
    const pts = det.hourly ?? [];
    if (pts.length > 1) {
      body.append(barChart({ labels: pts.map((p) => fmtTime(p.start)), series: [{ name: "Tokens", color: catColor(0), values: pts.map((p) => p.total_tokens) }],
        fmt: fmtCompact, title: "Tokens per hour", desc: "Hourly tokens of this session." }));
    }
  } catch {
    /* the detail is optional */
  }
}

registerWidget({
  id: "sessions",
  title: "Sessions",
  render() {
    const rows = sessions();
    const cols: Column<Session>[] = [
      { label: "Tool", get: (r) => dimLabel("tool", r.tool) },
      { label: "Project", get: (r) => dimLabel("project", r.proj) },
      { label: "Start", get: (r) => r.start, render: (r) => fmtTime(r.start) },
      { label: "Duration", num: true, get: (r) => Date.parse(r.end) - Date.parse(r.start), fmt: fmtDuration },
      { label: "Models", get: (r) => r.models.join(", ") },
      { label: "Calls", num: true, get: (r) => r.events, fmt: fmtInt },
      { label: "Tokens", num: true, get: sessionTotal, fmt: fmtInt },
      { label: `Cost (${S.money.code})`, num: true, get: (r) => r.cost, render: (r) => (r.unpriced && !r.cost ? h("span", { class: "muted" }, "price unknown") : S.money(r.cost)) },
    ];
    for (const [tool, ext] of brickExtensions()) if (ext.sessionColumn && rows.some((r) => r.tool === tool)) cols.push(ext.sessionColumn);
    return card(`Sessions (${fmtInt(rows.length)})`, dataTable({ cols, rows, sort: 2, pageSize: 50, onRow: (r) => void sessionDetail(r), caption: "Sessions", empty: "No sessions in the selected period." }));
  },
});
