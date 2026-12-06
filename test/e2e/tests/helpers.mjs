// SPDX-License-Identifier: GPL-3.0-only
import { expect } from "@playwright/test";

// guard blocks every request that is not file:, data: or blob: and records
// console errors, page errors and CSP violations.
export async function guard(page, allowOrigin) {
  const out = { errors: [], requests: [] };
  page.on("console", (m) => { if (m.type() === "error") out.errors.push(m.text()); });
  page.on("pageerror", (e) => out.errors.push(String(e)));
  await page.route("**/*", (route) => {
    const u = route.request().url();
    if (u.startsWith("file:") || u.startsWith("data:") || u.startsWith("blob:") || (allowOrigin && u.startsWith(allowOrigin))) {
      return route.continue();
    }
    out.requests.push(u);
    return route.abort();
  });
  return out;
}

export async function noLeaks(page) {
  const html = await page.content();
  expect(html).not.toContain("SEETOK_CANARY");
  return html;
}

export const VIEWS = ["Timeline", "Tools", "Providers", "Models", "Projects", "Sessions", "Sources", "About", "Overview"];

export async function visitAll(page) {
  const nav = page.getByRole("navigation", { name: "Views" });
  for (const v of VIEWS) {
    await nav.getByRole("button", { name: v, exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: v })).toBeVisible();
    await noLeaks(page);
  }
}

// contrast ratio of two #rrggbb colors (WCAG).
export function contrast(a, b) {
  const lum = (hex) => {
    const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
    return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
  };
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}
