// SPDX-License-Identifier: GPL-3.0-only
// One card per tool with its sources, statuses, formats, counters and the
// friendly empty states (texts come from the brick descriptors).

import { h, s, fmtAgo, fmtInt, ICONS } from "../dom";
import { dataTable } from "../charts";
import { badge, banner, card } from "../components";
import { S, dimLabel } from "../state";
import type { ModelOut, SourceOut, SourceStats, Tool } from "../types";
import { registerWidget } from "./registry";

const STATUS_KIND: Record<string, string> = { ok: "ok", unsupported_format: "warn", permission_denied: "err", error: "err" };
const STATUS_LABEL: Record<string, string> = {
  ok: "collecting", installed_no_data: "installed, no data", not_installed: "not installed", unsupported_format: "unsupported format",
  permission_denied: "permission denied", error: "error", disabled: "disabled",
};

function toolLinks(t: Tool): [string, string][] {
  const out: [string, string][] = [];
  if (t.docs_url) out.push(["How seetok reads " + (t.name || t.id), t.docs_url]);
  if (t.upstream_url) out.push([(t.name || t.id) + " documentation", t.upstream_url]);
  return out;
}

function skipList(stats: SourceStats | undefined): string {
  const entries = Object.entries(stats?.skipped ?? {}).filter(([, v]) => v > 0).sort((a, b) => b[1] - a[1]);
  return entries.length ? entries.map(([k, v]) => `${k.replace(/_/g, " ")}: ${fmtInt(v)}`).join(", ") : "none";
}

function sourceCard(t: Tool, srcs: SourceOut[]): HTMLElement {
  const best = srcs.find((x) => x.status === "ok") ?? srcs[0];
  const status = best ? best.status : "not_installed";
  const body: (HTMLElement | null)[] = [h("div", { class: "head" },
    s("svg", { viewBox: "0 0 24 24", "aria-hidden": "true" }, s("path", { d: t.icon || ICONS.tools, stroke: t.color, fill: "none" })),
    h("h2", null, t.name || t.id), badge(STATUS_LABEL[status] ?? status, STATUS_KIND[status]))];
  if (!t.available) body.push(banner("warn", "This tool's collector is not available in this build; its stored events are still shown."));
  const empty = t.empty_states?.[status];
  if (status !== "ok" && empty) body.push(h("p", null, empty));
  if (status === "ok" && t.notice) body.push(h("p", { class: "muted" }, t.notice));
  for (const src of srcs.filter((x) => x.kind !== "none")) {
    body.push(h("dl", null,
      h("dt", null, "Status"), h("dd", null, STATUS_LABEL[src.status] ?? src.status, src.detail ? " — " + src.detail : ""),
      h("dt", null, "Kind"), h("dd", null, src.kind),
      h("dt", null, "Found by"), h("dd", null, src.origin === "default" ? "default location" : src.origin),
      src.path_hint ? [h("dt", null, "Location"), h("dd", { class: "mono" }, src.path_hint)] : null,
      h("dt", null, "Format"), h("dd", null, src.format || "—"),
      h("dt", null, "Events stored"), h("dd", null, fmtInt(src.events)),
      h("dt", null, "Last collection"), h("dd", null, fmtAgo(src.last_seen)),
      h("dt", null, "Files"), h("dd", null, `${fmtInt(src.last_stats.files_seen)} seen, ${fmtInt(src.last_stats.files_changed)} changed in the last run`),
      h("dt", null, "Skipped records"), h("dd", null, skipList(src.total_stats))));
  }
  if (["unsupported_format", "error", "permission_denied"].includes(status)) body.push(h("p", { class: "muted" }, "Run ", h("kbd", null, "seetok doctor"), " for details."));
  body.push(h("p", { class: "links" }, toolLinks(t).map(([txt, href]) => h("a", { href, target: "_blank", rel: "noopener noreferrer" }, txt))));
  return h("section", { class: "card source-card", "aria-label": (t.name || t.id) + " source" }, body);
}

registerWidget({
  id: "sources",
  title: "Sources",
  render() {
    const by = new Map<string, SourceOut[]>();
    for (const src of S.data.sources) by.set(src.tool, [...(by.get(src.tool) ?? []), src]);
    const tools = S.data.tools.filter((t) => t.available || by.has(t.id));
    const grid = h("div", { class: "row" });
    grid.style.setProperty("--cols", String(Math.min(3, Math.max(1, tools.length))));
    for (const t of tools) grid.append(sourceCard(t, by.get(t.id) ?? []));
    return grid;
  },
});

registerWidget({
  id: "price-status",
  title: "Models and prices",
  render() {
    const rows = S.data.models;
    const status = (m: ModelOut): HTMLElement =>
      !m.billable ? badge("activity only") : m.unpriced_events ? badge("price unknown", "warn") : m.partial_events ? badge("partial", "warn") : badge("priced", "ok");
    return card(this.title, h("div", null,
      rows.some((m) => m.unpriced_events) ? banner("warn", "Some models have no known price; their cost is not estimated. Add them to prices.yaml or run: seetok prices show --unknown") : null,
      dataTable<ModelOut>({
        cols: [
          { label: "Model", get: (r) => r.model, render: (r) => h("span", { class: "mono" }, r.model) },
          { label: "Provider", get: (r) => r.provider },
          { label: "Tool", get: (r) => dimLabel("tool", r.tool) },
          { label: "Calls", num: true, get: (r) => r.events, fmt: fmtInt },
          { label: "Status", get: (r) => r.unpriced_events, render: status },
          { label: "Input / Output per MTok (USD)", get: (r) => (r.entry ? Number(r.entry.input) : -1), render: (r) => (r.entry ? `$${Number(r.entry.input)} / $${Number(r.entry.output)}` : "—") },
          { label: "Price source", get: (r) => r.entry?.layer ?? "", render: (r) => (r.entry ? (r.entry.source_url ? h("a", { href: r.entry.source_url, target: "_blank", rel: "noopener noreferrer" }, r.entry.layer) : r.entry.layer) : "—") },
        ],
        rows, sort: 3, caption: "Models", empty: "No models yet.",
      })));
  },
});
