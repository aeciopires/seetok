// SPDX-License-Identifier: GPL-3.0-only
// Material 3 components used by the widgets: cards, chips, segmented buttons,
// select fields, banners, dialogs.

import { h, clear, icon, type Child } from "./dom";

export function card(title: string, body: HTMLElement | (() => HTMLElement), opts: { table?: () => HTMLElement } = {}): HTMLElement {
  const head = h("h2", null, title);
  const el = h("section", { class: "card", "aria-label": title }, head);
  const tableFn = opts.table;
  if (tableFn && typeof body === "function") {
    let showTable = false;
    const holder = h("div");
    const btn = h("button", { class: "icon-btn", title: "View as table", "aria-pressed": "false" }, icon("table"));
    const render = (): void => {
      clear(holder).append(showTable ? tableFn() : body());
      btn.setAttribute("aria-pressed", String(showTable));
      btn.title = showTable ? "View as chart" : "View as table";
      clear(btn).append(icon(showTable ? "chart" : "table"));
    };
    btn.addEventListener("click", () => { showTable = !showTable; render(); });
    head.append(h("span", { class: "actions" }, btn));
    el.append(holder);
    render();
  } else {
    el.append(typeof body === "function" ? body() : body);
  }
  return el;
}

export function segmented<T extends string>(options: [T, string][], value: T, onChange: (v: T) => void, label: string): HTMLElement {
  return h("div", { class: "segmented", role: "group", "aria-label": label }, options.map(([v, l]) =>
    h("button", { type: "button", "aria-pressed": String(v === value), onclick: () => onChange(v) }, l)));
}

export function chipGroup(options: [string, string][], value: string, onChange: (v: string) => void, label: string): HTMLElement {
  return h("div", { class: "chips", role: "group", "aria-label": label }, options.map(([v, l]) =>
    h("button", { type: "button", class: "chip", "aria-pressed": String(v === value), onclick: () => onChange(v) }, l)));
}

export function selectFilter(label: string, options: [string, string][], selected: string[], onChange: (v: string[]) => void): HTMLElement {
  const sel = h("select", { "aria-label": label, onchange: (e: Event) => { const v = (e.target as HTMLSelectElement).value; onChange(v ? [v] : []); } },
    h("option", { value: "" }, "All"),
    options.map(([v, l]) => h("option", { value: v, selected: selected.length === 1 && selected[0] === v }, l)));
  return h("label", { class: "field" }, label, sel);
}

function links(items: [string, string][] | undefined): HTMLElement | null {
  return items && items.length
    ? h("p", { class: "links" }, items.map(([t, href]) => h("a", { href, target: "_blank", rel: "noopener noreferrer" }, t)))
    : null;
}

export function banner(kind: "" | "warn" | "err", text: string, ls?: [string, string][]): HTMLElement {
  return h("div", { class: "banner " + kind, role: kind === "err" ? "alert" : "note" },
    icon(kind === "warn" || kind === "err" ? "warn" : "info"), h("div", null, h("p", null, text), links(ls)));
}

export function emptyState(title: string, text: string, ls?: [string, string][]): HTMLElement {
  return h("div", { class: "empty" }, h("h3", null, title), h("p", null, text), links(ls));
}

export function badge(text: string, kind?: string): HTMLElement {
  return h("span", { class: "badge " + (kind ?? "") }, text);
}

export function dialog(title: string, body: Child, actions?: Child): HTMLDialogElement {
  const d = h("dialog", { "aria-label": title });
  d.append(h("h2", null, title), ...[body].flat() as Node[]);
  d.append(h("div", { class: "actions" }, actions ?? null, h("button", { class: "btn text", onclick: () => d.close() }, "Close")));
  d.addEventListener("close", () => d.remove());
  document.body.append(d);
  d.showModal();
  return d;
}
