// SPDX-License-Identifier: GPL-3.0-only
// Served UI: `seetok watch` over copied fixture sources (read-only mounts are
// simulated by copying), driven through the browser.
import { test, expect } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { copyHome, guard, noLeaks, srcArgs, start, visitAll } from "./helpers.mjs";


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
    // Manual-only refresh: the next collection says so.
    const info = page.locator("#collect-info");
    await expect(info).toContainText("Last collection: ");
    await expect(info).toContainText("Next collection: manual only");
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

test("collection times: countdown ticks, scheduled data arrives without reload", async ({ page }) => {
  const dir = copyHome();
  const { proc, url, token } = await start(["--foreground", "--offline", "--quiet", "--timezone", "UTC", "--data-dir", `${dir}/data`, "--listen", "127.0.0.1:0",
    "--refresh-interval", "10s", ...srcArgs(`${dir}/home`)]);
  try {
    const g = await guard(page, url);
    await page.goto(url + "#token=" + token + "&p=all");
    const info = page.locator("#collect-info");
    await expect(info).toContainText(/Last collection: \w{3} \d{1,2}, \d{1,2}:\d{2}:\d{2} [AP]M \(\d+ s ago\)/);
    await expect(info).toContainText(/Next collection: \w{3} \d{1,2}, \d{1,2}:\d{2}:\d{2} [AP]M \(in \d+ s\)/);
    // The countdown changes every second without a request.
    const next = info.locator(".ci-item").nth(1);
    const t0 = await next.textContent();
    await expect(next).not.toHaveText(t0, { timeout: 3000 });
    // New data is picked up by the next scheduled collection, with no reload.
    await page.evaluate(() => { window.__noReload = true; });
    const calls = page.locator(".kpi", { hasText: "Sessions" }).locator(".sub");
    const before = await calls.textContent();
    const last0 = await info.locator(".ci-item").first().locator("time").getAttribute("datetime");
    const f = `${dir}/home/claude/projects/-home-user-project-2/22222222-2222-4222-8222-222222222222.jsonl`;
    fs.appendFileSync(f, JSON.stringify({ type: "assistant", timestamp: "2026-10-21T00:00:00Z", sessionId: "s8", requestId: "r8",
      message: { id: "m8", model: "claude-sonnet-4-5", usage: { input_tokens: 1, output_tokens: 1 } } }) + "\n");
    await expect(calls).not.toHaveText(before, { timeout: 30_000 });
    await expect(info.locator(".ci-item").first().locator("time")).not.toHaveAttribute("datetime", last0);
    expect(await page.evaluate(() => window.__noReload)).toBe(true);
    await noLeaks(page);
    expect(g.requests).toEqual([]);
    expect(g.errors).toEqual([]);
  } finally {
    proc.kill("SIGTERM");
  }
});
