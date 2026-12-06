// SPDX-License-Identifier: GPL-3.0-only
// Optional UI extension of the Cursor brick (core widgets never import it).
// Cursor has no billed tokens locally, so sessions show the context window peak.

import { fmtCompact, fmtInt } from "../dom";
import { registerBrickExtension } from "../widgets/registry";

registerBrickExtension("cursor", {
  sessionColumn: { label: "Context peak", num: true, get: (r) => r.ctx ?? 0, render: (r) => (r.ctx ? fmtCompact(r.ctx) : "—") },
  sessionFields: (se) => [["Context window peak", se.ctx ? fmtInt(se.ctx) + " tokens (not billed, not priced)" : "not reported"]],
});
