// SPDX-License-Identifier: GPL-3.0-only
// Widget bricks (plan 5.5). A widget declares the capabilities it needs; for
// a tool without them it shows "not reported by <tool>" instead of zeros.
// Views are declarative layouts (web/views/*.json) of widget ids.

import { h } from "../dom";
import { card } from "../components";
import { S, filtered } from "../state";
import type { Session } from "../types";
import type { Column } from "../charts";

export type WidgetOpts = Record<string, string | number | undefined>;
export type WidgetSpec = string | [string, WidgetOpts];

export interface Widget {
  id: string;
  title: string;
  requires?: string[];
  render(opts: WidgetOpts): HTMLElement;
}

// BrickExtension is an optional per-harness UI extension (web/src/bricks/<id>.ts).
export interface BrickExtension {
  notice?: () => HTMLElement | null;
  sessionColumn?: Column<Session>;
  sessionFields?: (se: Session) => [string, string][];
}

const WIDGETS = new Map<string, Widget>();
const BRICK_EXT = new Map<string, BrickExtension>();

export function registerWidget(w: Widget): void {
  WIDGETS.set(w.id, w);
}

// Core widgets never import an extension; they only ask the registry.
export function registerBrickExtension(toolId: string, ext: BrickExtension): void {
  BRICK_EXT.set(toolId, ext);
}
export const brickExtensions = (): [string, BrickExtension][] => [...BRICK_EXT.entries()];

// toolsLacking returns the selected tools that do not declare capability cap.
export function toolsLacking(cap: string): string[] {
  const ids = S.filters.tool.length ? S.filters.tool : [...new Set(filtered().map((r) => r.tool))];
  return ids.filter((id) => S.tools[id] && !(S.tools[id].capabilities || []).includes(cap)).map((id) => S.tools[id].name || id);
}

export function renderWidget(spec: WidgetSpec): HTMLElement {
  const [id, opts] = Array.isArray(spec) ? spec : [spec, {}];
  const w = WIDGETS.get(id);
  if (!w) return h("div", { class: "card" }, "Unknown widget " + id);
  try {
    return w.render(opts || {});
  } catch (e) {
    console.error(e);
    return card(w.title || id, h("p", { class: "muted" }, "This widget could not be drawn."));
  }
}
