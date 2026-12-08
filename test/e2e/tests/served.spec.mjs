// SPDX-License-Identifier: GPL-3.0-only
// Served UI: `seetok watch` over copied fixture sources (read-only mounts are
// simulated by copying), driven through the browser.
import { test, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { guard, noLeaks, visitAll } from "./helpers.mjs";

const BIN = path.resolve(".work/seetok");

// start runs seetok and resolves with the base URL and the session token
// printed as "Dashboard: <base>#token=<token>".
function start(args) {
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

function copyHome() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "seetok-e2e-"));
  fs.cpSync(".work/home", path.join(dir, "home"), { recursive: true });
  return dir;
}

function srcArgs(home) {
  return ["--no-default-paths", "--claude-path", `${home}/claude`, "--opencode-path", `${home}/opencode/sqlite-message`,
    "--opencode-path", `${home}/opencode/sqlite-session-message`, "--opencode-path", `${home}/opencode/legacy`, "--cursor-path", `${home}/cursor`];
}

test("watch: dashboard, refresh now picks up new data", async ({ page }) => {
  const dir = copyHome();
  const { proc, url, token } = await start(["--foreground", "--offline", "--quiet", "--timezone", "UTC", "--data-dir", `${dir}/data`, "--listen", "127.0.0.1:0",
    "--refresh-interval", "0", ...srcArgs(`${dir}/home`)]);
  try {
    const g = await guard(page, url);
    await page.goto(url + "#token=" + token + "&p=all");
    // The token leaves the address bar at once.
    await expect(page).not.toHaveURL(/token=/);
    await expect(page.locator(".kpi .label", { hasText: "Total tokens" })).toBeVisible();
    await expect(page.getByText(/Updated|Waiting/)).toBeVisible();
    await visitAll(page);
    await page.keyboard.press("1");
    const calls = page.locator(".kpi", { hasText: "Sessions" }).locator(".sub");
    const before = await calls.textContent();
    const f = `${dir}/home/claude/projects/-home-user-project-2/22222222-2222-4222-8222-222222222222.jsonl`;
    fs.appendFileSync(f, JSON.stringify({ type: "assistant", timestamp: "2026-10-20T00:00:00Z", sessionId: "s9", requestId: "r9",
      message: { id: "m9", model: "claude-sonnet-4-5", usage: { input_tokens: 1, output_tokens: 1 } } }) + "\n");
    await page.waitForTimeout(10_500); // refresh cooldown after the startup run
    await page.getByRole("button", { name: /Refresh now/ }).click();
    await expect(page.locator(".snackbar")).toContainText("Refreshed", { timeout: 20_000 });
    await expect(calls).not.toHaveText(before);
    await noLeaks(page);
    expect(g.requests).toEqual([]);
    expect(g.errors).toEqual([]);
  } finally {
    proc.kill("SIGTERM");
  }
});

test("empty home: friendly cards per tool; no token, no data", async ({ page, context }) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "seetok-empty-"));
  const { proc, url, token } = await start(["--foreground", "--offline", "--quiet", "--data-dir", `${dir}/data`, "--listen", "127.0.0.1:0", "--no-default-paths"]);
  try {
    await guard(page, url);
    // Without the token the page shell loads but shows no data.
    const other = await context.browser().newPage();
    await other.goto(url);
    await expect(other.getByRole("heading", { name: /Session token required/ })).toBeVisible();
    await other.close();
    await page.goto(url + "#token=" + token);
    await expect(page.getByText("seetok found no usage data")).toBeVisible();
    await page.goto(url + "#v=sources");
    await expect(page.getByRole("heading", { level: 1, name: "Sources" })).toBeVisible();
    for (const tool of ["Claude Code", "OpenCode", "Cursor"]) {
      const card = page.getByRole("region", { name: `${tool} source` });
      await expect(card).toBeVisible();
      await expect(card.getByRole("link", { name: new RegExp(`How seetok reads ${tool}`) })).toBeVisible();
    }
  } finally {
    proc.kill("SIGTERM");
  }
});
