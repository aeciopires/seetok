// SPDX-License-Identifier: GPL-3.0-only
// KPI cards with sparklines.

import { h, count, cssVar, fmtCompact, fmtInt, fmtPct, type Child } from "../dom";
import { sparkline } from "../charts";
import { S, series, summary, totalTokens } from "../state";
import { registerWidget, toolsLacking } from "./registry";

registerWidget({
  id: "kpis",
  title: "Key figures",
  render() {
    const sm = summary();
    const se = series("day", "");
    const tok = se.keys.map((k) => totalTokens(se.get(k, "")));
    const cost = se.keys.map((k) => se.get(k, "").cost);
    const unpriced = sm.unk ? `${count(sm.unk, "call")} without a price` : sm.part ? `${count(sm.part, "call")} priced as a lower bound` : "estimated from list prices";
    const kpi = (label: string, value: string, sub: string, spark?: Child): HTMLElement =>
      h("div", { class: "kpi", role: "listitem" }, h("div", { class: "label" }, label), h("div", { class: "value" }, value), h("div", { class: "sub" }, sub), spark ?? null);
    const notBillable = toolsLacking("billable");
    return h("div", { class: "kpis", role: "list" },
      kpi("Total tokens", fmtCompact(sm.total), `${fmtCompact(sm.in)} in · ${fmtCompact(sm.out)} out · ${fmtCompact(sm.cr + sm.cw5 + sm.cw1h)} cache`, sparkline(tok, cssVar("--md-sys-color-primary"))),
      kpi("Estimated cost (" + S.money.code + ")", (sm.part ? "≥ " : "") + S.money(sm.cost), unpriced, sparkline(cost, cssVar("--md-sys-color-tertiary"))),
      kpi("Sessions", fmtInt(sm.sessions), count(sm.ev, "model call")),
      kpi("Active hours", fmtInt(sm.activeHours), "hours with at least one call"),
      kpi("Cache hit ratio", fmtPct(sm.cacheHit), "cache read / prompt input"),
      kpi("Burn rate", fmtCompact(sm.burnTokens) + " tok/h", S.money(sm.burnCost) + " per active hour"),
      notBillable.length ? kpi("Activity only", notBillable.join(", "), "no billed tokens reported") : null);
  },
});
