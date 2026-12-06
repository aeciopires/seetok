// SPDX-License-Identifier: GPL-3.0-only
// Declarative view layouts (web/views/*.json), bundled by esbuild.

import type { WidgetSpec } from "./widgets/registry";
import about from "../views/about.json";
import models from "../views/models.json";
import overview from "../views/overview.json";
import projects from "../views/projects.json";
import providers from "../views/providers.json";
import sessions from "../views/sessions.json";
import sources from "../views/sources.json";
import timeline from "../views/timeline.json";
import tools from "../views/tools.json";

export interface View {
  title: string;
  rows: WidgetSpec[][];
}

// JSON tuples widen to arrays, so the layouts are asserted to the View shape.
export const VIEWS = { overview, timeline, tools, providers, models, projects, sessions, sources, about } as unknown as Record<string, View>;
export const NAV = ["overview", "timeline", "tools", "providers", "models", "projects", "sessions", "sources", "about"];
