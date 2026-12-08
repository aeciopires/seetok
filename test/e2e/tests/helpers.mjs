// SPDX-License-Identifier: GPL-3.0-only
import { expect } from "@playwright/test";
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
const BIN = path.resolve(".work/seetok");

// start runs seetok and resolves with the base URL and the session token
// printed as "Dashboard: <base>#token=<token>".
export function start(args) {
  return new Promise((resolve, reject) => {
    const p = spawn(BIN, args, { stdio: ["ignore", "pipe", "pipe"] });
    let out = "";
    p.stdout.on("data", (d) => {
      out += d;
      const m = out.match(/Dashboard: (http:\/\/\S+\/)#token=([0-9a-f]{64})/);
      if (m) resolve({ proc: p, url: m[1], token: m[2] });
    });
    p.on("exit", (code) => reject(new Error("seetok exited " + code + ": " + out)));
  });
}

export function copyHome() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "seetok-e2e-"));
  fs.cpSync(".work/home", path.join(dir, "home"), { recursive: true });
  return dir;
}

export function srcArgs(home) {
  return ["--no-default-paths", "--claude-path", `${home}/claude`, "--opencode-path", `${home}/opencode/sqlite-message`,
    "--opencode-path", `${home}/opencode/sqlite-session-message`, "--opencode-path", `${home}/opencode/legacy`, "--cursor-path", `${home}/cursor`];
}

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
