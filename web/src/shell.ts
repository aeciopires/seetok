// SPDX-License-Identifier: GPL-3.0-only
// The application shell: top bar, navigation rail, views, refresh (watch
// mode), JSON export of the view (optionally anonymized) and keyboard
// shortcuts.

import { h, s, clear, count, cssVar, download, fmtAgo, fmtCountdown, fmtInt, fmtStamp, icon, snackbar, storageGet, storageSet, validDate } from "./dom";
import { chipGroup, banner, card, dialog, emptyState, selectFilter } from "./components";
import { S, DIMS, PRESETS, breakdown, dimLabel, range, readHash, series, sessions, setData, summary, toolsInData, writeHash } from "./state";
import { api, apiStatus, Unauthorized } from "./api";
import { NAV, VIEWS } from "./views";
import { renderWidget } from "./widgets/registry";
import type { Dim, Payload, Session, Status } from "./types";

const R = { status: null as Status | null, pollTimer: 0, tickTimer: 0, lastSnapshot: null as number | null, refreshing: false, waitFor: 0 };

const mode = (): string => S.data?.meta.mode ?? "export";

export function applyTheme(t: string): void {
  document.documentElement.setAttribute("data-theme", t);
  storageSet("local", "seetok-theme", t);
}

function toggleTheme(): void {
  applyTheme(document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark");
  update();
}

export const loadServed = (): Promise<Payload> => api<Payload>("/api/v1/dataset");

function logo(): SVGElement {
  const cells: [number, number, string][] = [[3, 2, "f"], [4, 2, "f"], [5, 2, "f"], [1, 3, "f"], [2, 3, "f"], [4, 3, "a"], [6, 3, "f"], [7, 3, "f"], [0, 4, "f"],
    [3, 4, "a"], [4, 4, "a"], [5, 4, "a"], [8, 4, "f"], [1, 5, "f"], [2, 5, "f"], [4, 5, "a"], [6, 5, "f"], [7, 5, "f"], [3, 6, "f"], [4, 6, "f"], [5, 6, "f"]];
  const on = cssVar("--md-sys-color-on-surface"), acc = cssVar("--md-sys-color-primary");
  return s("svg", { viewBox: "0 14 128 100", "aria-hidden": "true" }, cells.map(([x, y, c]) =>
    s("rect", { x: 2 + x * 14, y: 2 + y * 14, width: 12, height: 12, rx: 2.5, fill: c === "a" ? acc : on })));
}

// collectionInfo shows the last collection and, on the live dashboard, the
// next one with a countdown. tick() refreshes it every second in place.
function collectionInfo(): HTMLElement {
  if (mode() === "export") return h("span", { class: "updated" }, "Data from " + new Date(S.data.meta.generated_at).toLocaleString("en-US"));
  const st = R.status;
  const fin = st?.last_snapshot?.finished_at;
  const item = (label: string, iso: string | undefined, text: string): HTMLElement =>
    h("span", { class: "ci-item" }, h("span", { class: "ci-label" }, label + ":"), " ", validDate(iso) ? h("time", { datetime: iso }, text) : h("span", null, text));
  const last = !st ? "…" : st.running ? "collecting now…" : validDate(fin) ? `${fmtStamp(fin as string)} (${fmtAgo(fin)})` : "none yet";
  const parts = [item("Last collection", st?.running ? undefined : fin, last)];
  if (mode() === "watch") {
    const nx = st?.next_collection;
    let next = "…";
    if (st && !st.refresh_interval_seconds) next = "manual only";
    else if (st && validDate(nx)) {
      const ms = Date.parse(nx as string) - Date.now();
      next = `${fmtStamp(nx as string)} (${ms > 0 ? "in " + fmtCountdown(ms) : "due now"})`;
    } else if (st) next = "after the first collection";
    parts.push(item("Next collection", nx, next));
  }
  return h("div", { class: "collect-info", id: "collect-info" }, parts);
}

function tick(): void {
  document.getElementById("collect-info")?.replaceWith(collectionInfo());
}

function topbar(): HTMLElement {
  const f = S.filters;
  const opts = (dim: Dim): [string, string][] => {
    if (dim === "tool") return toolsInData().map((t) => [t.id, t.name || t.id]);
    if (dim === "project") return S.data.dims.project.map((p): [string, string] => [p.id, p.name]).sort((a, b) => a[1].localeCompare(b[1]));
    return [...S.data.dims[dim]].sort().map((v): [string, string] => [v, v]);
  };
  const set = (k: Dim) => (v: string[]): void => { f[k] = v; update(); };
  return h("header", { class: "topbar" },
    h("div", { class: "brand" }, logo(), h("span", null, S.data.meta.title || "seetok"), h("span", { class: "ver" }, S.data.meta.version)),
    chipGroup(PRESETS, f.preset, (v) => { f.preset = v; update(); }, "Date range"),
    f.preset === "custom" ? [
      h("label", { class: "field" }, "From", h("input", { type: "date", value: f.from, onchange: (e: Event) => { f.from = (e.target as HTMLInputElement).value; update(); } })),
      h("label", { class: "field" }, "To", h("input", { type: "date", value: f.to, onchange: (e: Event) => { f.to = (e.target as HTMLInputElement).value; update(); } })),
    ] : null,
    (Object.keys(DIMS) as Dim[]).map((d) => selectFilter(DIMS[d], opts(d), f[d], set(d))),
    h("span", { class: "spacer" }),
    collectionInfo(),
    mode() === "watch" ? h("button", { class: "btn tonal", id: "refresh-btn", onclick: () => void refreshNow(), disabled: R.refreshing, title: "Refresh now (r)" },
      h("span", { class: R.refreshing ? "spin" : "" }, icon("refresh")), R.refreshing ? "Refreshing…" : "Refresh now") : null,
    h("button", { class: "icon-btn", title: "Export this view as JSON (e)", "aria-label": "Export this view as JSON", onclick: exportDialog }, icon("download")),
    h("button", { class: "icon-btn", title: "Switch theme (t)", "aria-label": "Switch between dark and light theme", onclick: toggleTheme }, icon("theme")),
    h("button", { class: "icon-btn", title: "Keyboard shortcuts (?)", "aria-label": "Keyboard shortcuts", onclick: shortcuts }, icon("keyboard")));
}

function rail(): HTMLElement {
  return h("nav", { class: "rail", "aria-label": "Views" }, NAV.map((v, i) => h("button", {
    "aria-current": S.view === v ? "page" : null, title: `${VIEWS[v].title} (${i + 1})`,
    onclick: () => { S.view = v; update(); window.scrollTo(0, 0); },
  }, h("span", { class: "ind" }, icon(v)), VIEWS[v].title)));
}

function renderView(): HTMLElement {
  const view = VIEWS[S.view] ?? VIEWS.overview;
  const main = h("main", { id: "main", tabindex: "-1" }, h("h1", null, view.title));
  if (R.status?.running && !S.rows.length) main.append(h("div", { class: "card" }, h("p", null, "The first collection is running…"), h("div", { class: "progress", role: "progressbar", "aria-label": "Collecting" })));
  if (!S.rows.length && !S.data.sessions.length && S.view !== "sources" && S.view !== "about") {
    main.append(card("No usage data yet", emptyState("seetok found no usage data",
      "None of the supported AI tools has usage data on this computer yet, or their data is in a location seetok does not know. The Sources view explains what was found for each tool.",
      [["Open the Sources view", "#v=sources"]])));
  }
  for (const row of view.rows) {
    const el = h("div", { class: "row" });
    el.style.setProperty("--cols", String(row.length));
    for (const spec of row) el.append(renderWidget(spec));
    main.append(el);
  }
  main.append(h("footer", { class: "foot" }, `seetok ${S.data.meta.version} — ${S.data.meta.license} — `,
    h("a", { href: S.data.meta.source_url, target: "_blank", rel: "noopener noreferrer" }, S.data.meta.source_url)));
  return main;
}

export function update(replaceHash = false): void {
  writeHash(replaceHash);
  const app = document.getElementById("app") as HTMLElement;
  const focusId = document.activeElement?.id;
  clear(app).append(h("div", { class: "shell" }, topbar(), rail(), renderView()));
  if (focusId) document.getElementById(focusId)?.focus();
}

// tokenRequired replaces the page when the API refuses the session token.
export function tokenRequired(): void {
  clearTimeout(R.pollTimer);
  clearInterval(R.tickTimer);
  const app = document.getElementById("app") as HTMLElement;
  clear(app).append(h("main", { class: "token-required" }, h("section", { class: "card", "aria-label": "Session token required" },
    h("h1", null, icon("lock"), " Session token required"),
    h("p", null, "Open the dashboard with the address printed by seetok when it started (it ends with #token=...). The token protects your usage data from other users and programs on this computer."),
    h("p", { class: "muted" }, "Lost it? Run ", h("kbd", null, "seetok"), " again: it prints the address of the running dashboard."))));
}

async function refreshNow(): Promise<void> {
  if (mode() !== "watch" || R.refreshing) return;
  R.refreshing = true;
  update(true);
  try {
    const res = await apiStatus("/api/v1/refresh", { method: "POST", headers: { "X-Seetok-Request": "1" } });
    if (res.status === 409) snackbar("A collection is already running.");
    else if (res.status === 429) snackbar("A refresh just ran; try again in a few seconds.");
    else if (res.status !== 202) snackbar("Refresh failed (HTTP " + res.status + ").");
    else R.waitFor = (res.body as { snapshot_id: number }).snapshot_id;
  } catch (e) {
    if (e instanceof Unauthorized) return tokenRequired();
    snackbar("Refresh failed: the server is not reachable.");
  }
  void pollStatus();
}

export async function pollStatus(): Promise<void> {
  clearTimeout(R.pollTimer);
  if (mode() === "export") return;
  if (!R.tickTimer) {
    R.tickTimer = window.setInterval(tick, 1000);
    // Background tabs throttle timers: check again when the tab is shown.
    document.addEventListener("visibilitychange", () => { if (document.visibilityState === "visible") void pollStatus(); });
  }
  try {
    const st = await api<Status>("/api/v1/status");
    R.status = st;
    const last = st.last_snapshot?.id ?? null;
    if (!st.running && last !== null && last !== R.lastSnapshot) {
      const first = R.lastSnapshot === null;
      R.lastSnapshot = last;
      if (!first || R.waitFor) {
        setData(await loadServed());
        if (R.waitFor) {
          snackbar(`Refreshed: ${count(st.last_snapshot?.events_new ?? 0, "new model call")}, ${fmtInt(st.last_snapshot?.skipped ?? 0)} skipped records.`);
          R.waitFor = 0;
        }
      }
      R.refreshing = false;
      update(true);
    } else if (R.refreshing && !st.running && !R.waitFor) {
      R.refreshing = false;
      update(true);
    } else {
      tick();
    }
    // While a collection runs, every 5 s; otherwise right after the next
    // scheduled collection starts (or every interval, at least 5 s).
    let every = st.running || R.refreshing ? 5000 : Math.max(5000, (st.refresh_interval_seconds || 60) * 1000);
    if (!st.running && validDate(st.next_collection)) every = Math.min(every, Math.max(2000, Date.parse(st.next_collection as string) - Date.now() + 1500));
    R.pollTimer = window.setTimeout(() => void pollStatus(), every);
  } catch (e) {
    if (e instanceof Unauthorized) return tokenRequired();
    R.pollTimer = window.setTimeout(() => void pollStatus(), 15000);
  }
}

const ANON_KEY = "seetok-export-anonymize";

// exportDialog explains what a view export reveals and offers to anonymize it
// (the same rewrite as `seetok export --anonymize`) before downloading.
function exportDialog(): void {
  const already = S.data.meta.anonymized === true;
  const remembered = storageGet("local", ANON_KEY) === "1";
  const box = h("input", { type: "checkbox", id: "export-anonymize", checked: already || remembered, disabled: already });
  const body = h("div", null,
    h("p", null, "A JSON file with the numbers of this view. It has no prompts, answers or code, but it shows when you worked, which models you used, what it cost and your project names."),
    h("label", { class: "check", for: "export-anonymize" }, box,
      h("span", null, h("strong", null, "Anonymize"), h("br"),
        h("span", { class: "muted" }, already
          ? "This data is already anonymized."
          : "Replace project names, project ids and session ids by project-1, session-1, ... Totals stay the same."))));
  const d = dialog("Export this view", body, h("button", {
    class: "btn", onclick: () => {
      if (!already) storageSet("local", ANON_KEY, box.checked ? "1" : "0");
      exportView(box.checked);
      d.close();
    },
  }, icon("download"), "Download"));
}

// anonymizer maps project ids and session ids to ordinals, consistently for
// one export. Projects follow the payload order; sessions are numbered by
// start time, like the server-side anonymization.
function anonymizer(): { project: (id: string) => string; session: (se: Session) => Session } {
  const projects = new Map<string, string>();
  const project = (id: string): string => {
    if (!id || id === "unknown") return id;
    let v = projects.get(id);
    if (!v) projects.set(id, (v = `project-${projects.size + 1}`));
    return v;
  };
  for (const p of S.data.dims.project) project(p.id);
  const order = [...(S.data.sessions || [])].sort((a, b) => Date.parse(a.start) - Date.parse(b.start) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  const ids = new Map(order.map((se, i) => [se.id, `session-${i + 1}`]));
  return { project, session: (se) => ({ ...se, id: ids.get(se.id) ?? se.id, proj: project(se.proj) }) };
}

function exportView(anonymize = false): void {
  const [from, to] = range();
  const se = series(S.filters.gran, "");
  const anon = anonymize ? anonymizer() : null;
  const bdName = (d: Dim, key: string): { key: string; name: string } => {
    if (anon && d === "project" && key && key !== "unknown") return { key: anon.project(key), name: anon.project(key) };
    return { key, name: dimLabel(d, key) };
  };
  const out = {
    seetok: { version: S.data.meta.version, license: S.data.meta.license, source: S.data.meta.source_url },
    view: S.view, generated_at: new Date().toISOString(), timezone: S.data.meta.timezone,
    anonymized: anonymize || S.data.meta.anonymized === true,
    filters: { ...S.filters, project: anon ? S.filters.project.map(anon.project) : S.filters.project,
      from_ms: Number.isFinite(from) ? from : null, to_ms: Number.isFinite(to) ? to : null },
    currency: S.data.meta.currency, cost_unit: "pico-USD (1 USD = 1e12)",
    summary: summary(),
    series: se.keys.map((k, i) => ({ period: k, label: se.labels[i], ...se.get(k, "") })),
    breakdown: Object.fromEntries((Object.keys(DIMS) as Dim[]).map((d) => [d, breakdown(d).map((x) => ({ ...x, ...bdName(d, x.key) }))])),
    sessions: S.view === "sessions" ? (anon ? sessions().map(anon.session) : sessions()) : undefined,
  };
  download(`seetok-${S.view}${anonymize ? "-anonymized" : ""}.json`, JSON.stringify(out, null, 2), "application/json");
}

function shortcuts(): void {
  const rows: [string, string][] = [["1–9", "Switch view"], ["t", "Switch theme"], ["r", "Refresh now (live dashboard)"], ["e", "Export this view as JSON"], ["?", "Show this help"], ["Esc", "Close a dialog"]];
  dialog("Keyboard shortcuts", h("table", { class: "data" }, h("tbody", null, rows.map(([k, d]) => h("tr", null, h("td", null, h("kbd", null, k)), h("td", null, d))))));
}

export function installKeys(): void {
  document.addEventListener("keydown", (e) => {
    const tag = (e.target as HTMLElement).tagName;
    if (e.ctrlKey || e.metaKey || e.altKey || /^(INPUT|SELECT|TEXTAREA)$/.test(tag) || document.querySelector("dialog[open]") || !S.data) return;
    if (/^[1-9]$/.test(e.key)) { S.view = NAV[Number(e.key) - 1]; update(); }
    else if (e.key === "t") toggleTheme();
    else if (e.key === "r") void refreshNow();
    else if (e.key === "e") exportDialog();
    else if (e.key === "?") shortcuts();
  });
  const onNav = (): void => { if (S.data) { readHash(); update(true); } };
  window.addEventListener("popstate", onNav);
  window.addEventListener("hashchange", onNav);
}

export function loadFailed(msg: string): void {
  clear(document.getElementById("app") as HTMLElement).append(h("main", null, banner("err", "The dashboard data could not be loaded: " + msg)));
}

export const savedTheme = (): string => storageGet("local", "seetok-theme") || "dark";
