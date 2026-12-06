// SPDX-License-Identifier: GPL-3.0-only
// Notices (top of the overview) and the About view.

import { h, count, fmtInt, validDate, type Child } from "../dom";
import { banner, card } from "../components";
import { S, filtered, summary } from "../state";
import { brickExtensions, registerWidget } from "./registry";
import { fmtTime } from "./sessions";

registerWidget({
  id: "notices",
  title: "Notices",
  render() {
    const out: (HTMLElement | null)[] = [];
    const cur = S.data.meta.currency;
    if (cur.missing && cur.code !== "USD") {
      out.push(banner("warn", `No exchange rate for ${cur.code} is available yet, so amounts are shown in USD.` + (cur.last_error ? " Last error: " + cur.last_error : "")));
    }
    const ids = S.filters.tool.length ? S.filters.tool : [...new Set(filtered().map((r) => r.tool))];
    for (const id of ids) {
      const t = S.tools[id];
      if (t?.notice) out.push(banner("", t.notice, t.docs_url ? [["Learn more", t.docs_url]] : []));
    }
    for (const [tool, ext] of brickExtensions()) if (ext.notice && ids.includes(tool)) out.push(ext.notice());
    const sm = summary();
    if (sm.unk) out.push(banner("warn", `${count(sm.unk, "model call has", "model calls have")} no known price, so the estimated cost does not include ${sm.unk === 1 ? "it" : "them"}.`));
    const pub = S.data.prices?.published;
    if (pub?.last_error) {
      out.push(banner("warn", `The price table could not be updated; using version ${pub.version}${validDate(pub.downloaded_at) ? " from " + new Date(pub.downloaded_at as string).toLocaleDateString("en-US") : ""}.`));
    }
    return h("div", null, out);
  },
});

const dl = (pairs: [string, Child][]): HTMLElement =>
  h("dl", { class: "source-card" }, h("dl", null, pairs.map(([k, v]) => [h("dt", null, k), h("dd", null, v)])));

registerWidget({
  id: "about",
  title: "About",
  render() {
    const m = S.data.meta;
    const p = S.data.prices;
    const cur = m.currency;
    const src = h("a", { href: m.source_url, target: "_blank", rel: "noopener noreferrer" }, m.source_url);
    return h("div", null,
      h("div", { class: "row" }, card("seetok", dl([
        ["Version", m.version], ["License", m.license], ["Source", src], ["Mode", m.mode],
        ["Generated", new Date(m.generated_at).toLocaleString("en-US")], ["Timezone", m.timezone], ["Week starts on", m.week_start],
        ["Network", m.offline ? "offline (no outbound request)" : "price table and exchange-rate downloads only"],
        ["Project names", m.project_names], ["Data range", m.first && m.last ? `${fmtTime(m.first)} – ${fmtTime(m.last)}` : "no data"],
      ]))),
      h("div", { class: "row" },
        card("Prices", h("div", null, dl([
          ["Price table", p.version || m.price_table_version], ["Entries", fmtInt(p.entries || 0)],
          ["Published table", `${p.published?.version ?? "—"} (${p.published?.source ?? "embedded"})`],
          ["Last download", validDate(p.published?.downloaded_at) ? new Date(p.published.downloaded_at as string).toLocaleString("en-US") : "never"],
          ...(p.layers || []).map((l): [string, Child] => [`Layer: ${l.name}`, `${l.source}, ${fmtInt(l.entries)} entries`]),
        ]), h("p", { class: "muted" }, "Costs are estimates from the providers' list prices. A model without a known price is shown as \"price unknown\"; seetok never invents a price."))),
        card("Currency", dl([
          ["Display currency", cur.missing ? `${cur.code} (no rate yet: showing USD)` : cur.code],
          ["Rate", cur.per_usd ? `1 USD = ${cur.per_usd} ${cur.code}` : "—"],
          ["As of", validDate(cur.as_of) ? new Date(cur.as_of as string).toLocaleString("en-US") : "—"],
          ["Source", cur.source === "bcb-ptax" ? "Banco Central do Brasil (PTAX)" : cur.source || "—"],
        ]))),
      card("Privacy", h("div", null,
        h("p", null, "seetok reads only usage metadata (token counts, models, timestamps, session ids and working directories) from files the AI tools already keep on this computer. It never reads, stores or shows prompts, answers, code or secrets, never changes the tools' files, and sends no usage data anywhere."),
        h("p", { class: "muted" }, "Keyboard: press ", h("kbd", null, "?"), " for shortcuts."))));
  },
});
