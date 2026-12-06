// SPDX-License-Identifier: GPL-3.0-only
// Entry point: the same app serves the offline export (embedded payload) and
// the live dashboard (API with the session token).

import { h } from "./dom";
import { setData, readHash, S } from "./state";
import { takeToken, hasToken, Unauthorized } from "./api";
import { applyTheme, installKeys, loadFailed, loadServed, pollStatus, savedTheme, tokenRequired, update } from "./shell";
import { VIEWS } from "./views";
import type { Payload } from "./types";

// Widget bricks and optional per-harness extensions register themselves.
import "./widgets/kpis";
import "./widgets/timeseries";
import "./widgets/rankings";
import "./widgets/sessions";
import "./widgets/sources";
import "./widgets/about";
import "./bricks/cursor";

async function loadEmbedded(el: HTMLElement): Promise<Payload> {
  const enc = el.getAttribute("data-encoding") || "json";
  const text = el.textContent ?? "";
  if (enc === "json") return JSON.parse(text) as Payload;
  const b64 = text.trim().replace(/-/g, "+").replace(/_/g, "/");
  const bin = Uint8Array.from(atob(b64 + "===".slice((b64.length + 3) % 4)), (c) => c.charCodeAt(0));
  const stream = new Blob([bin]).stream().pipeThrough(new DecompressionStream("gzip"));
  return JSON.parse(await new Response(stream).text()) as Payload;
}

async function main(): Promise<void> {
  applyTheme(savedTheme());
  const embedded = document.getElementById("seetok-data");
  if (!embedded) takeToken(); // served UI: move the token out of the address bar first
  readHash();
  const app = document.getElementById("app") as HTMLElement;
  app.append(h("div", { class: "progress", role: "progressbar", "aria-label": "Loading" }));
  installKeys();
  try {
    if (embedded) setData(await loadEmbedded(embedded));
    else {
      if (!hasToken()) return tokenRequired();
      setData(await loadServed());
    }
  } catch (err) {
    if (err instanceof Unauthorized) return tokenRequired();
    return loadFailed((err as Error).message);
  }
  if (!VIEWS[S.view]) S.view = "overview";
  update(true);
  if (S.data.meta.mode !== "export") void pollStatus();
}

void main();
