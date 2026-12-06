// SPDX-License-Identifier: GPL-3.0-only
// Offline export: opened from file:// with every network request blocked.
import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import fs from "node:fs";
import { guard, noLeaks, visitAll, contrast } from "./helpers.mjs";

const URL = "file:///src/test/e2e/.work/seetok.html#p=all";

test("offline export: every view, no request, no error, no leak", async ({ page }) => {
  const g = await guard(page);
  await page.goto(URL);
  await expect(page.locator(".kpi .label", { hasText: "Total tokens" })).toBeVisible();
  await visitAll(page);
  const html = await noLeaks(page);
  expect(html).not.toContain("/home/user");
  expect(g.requests).toEqual([]);
  expect(g.errors).toEqual([]);
});

test("theme toggle, chart table view, keyboard and filters", async ({ page }) => {
  const g = await guard(page);
  await page.goto(URL);
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByRole("button", { name: "Switch between dark and light theme" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await page.getByRole("button", { name: "View as table" }).first().click();
  await expect(page.locator("table.data").first()).toBeVisible();
  await page.keyboard.press("2");
  await expect(page.getByRole("heading", { level: 1, name: "Timeline" })).toBeVisible();
  await page.getByRole("button", { name: "Week", exact: true }).click();
  await page.keyboard.press("1");
  await page.getByRole("combobox", { name: "Tool", exact: true }).selectOption({ label: "Claude Code" });
  await expect(page).toHaveURL(/tool=claude-code/);
  await page.goBack();
  await expect(page).not.toHaveURL(/tool=claude-code/);
  expect(g.errors).toEqual([]);
});

// exportView opens the export dialog, sets the Anonymize box and downloads.
async function exportView(page, anonymize) {
  await page.getByRole("button", { name: "Export this view as JSON" }).click();
  const box = page.getByRole("checkbox", { name: /Anonymize/ });
  if (anonymize) await box.check();
  else await box.uncheck();
  const [dl] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Download" }).click()]);
  return { name: dl.suggestedFilename(), text: fs.readFileSync(await dl.path(), "utf8") };
}

test("JSON export of the view contains no content", async ({ page }) => {
  const g = await guard(page);
  await page.goto(URL);
  const { name, text } = await exportView(page, false);
  const data = JSON.parse(text);
  expect(name).toBe("seetok-overview.json");
  expect(data.view).toBe("overview");
  expect(data.anonymized).toBe(false);
  expect(data.summary.ev).toBeGreaterThan(0);
  expect(text).not.toContain("SEETOK_CANARY");
  expect(g.errors).toEqual([]);
});

test("JSON export of the view can be anonymized", async ({ page }) => {
  const g = await guard(page);
  await page.goto(URL.replace("#p=all", "#p=all&v=sessions"));
  await expect(page.getByRole("heading", { level: 1, name: "Sessions" })).toBeVisible();
  const plain = await exportView(page, false);
  const anon = await exportView(page, true);
  const p = JSON.parse(plain.text), a = JSON.parse(anon.text);
  expect(anon.name).toBe("seetok-sessions-anonymized.json");
  expect(a.anonymized).toBe(true);
  expect(a.summary).toEqual(p.summary);
  expect(p.sessions.length).toBeGreaterThan(0);
  expect(a.sessions.length).toBe(p.sessions.length);
  expect(a.sessions.every((se) => /^session-\d+$/.test(se.id) && (se.proj === "unknown" || se.proj === "" || /^project-\d+$/.test(se.proj)))).toBe(true);
  for (const se of p.sessions) {
    expect(anon.text).not.toContain(se.id);
    expect(anon.text).not.toContain(se.id.split(":").pop());
  }
  for (const x of p.breakdown.project) {
    if (!x.key || x.key === "unknown") continue;
    expect(anon.text).not.toContain(x.key);
    expect(anon.text).not.toContain(`"${x.name}"`);
  }
  // The choice is remembered for the next export.
  await page.getByRole("button", { name: "Export this view as JSON" }).click();
  await expect(page.getByRole("checkbox", { name: /Anonymize/ })).toBeChecked();
  await page.getByRole("button", { name: "Close" }).click();
  expect(g.errors).toEqual([]);
});

test("chart colors reach 3:1 against both surfaces", async ({ page }) => {
  await guard(page);
  await page.goto(URL);
  for (const theme of ["dark", "light"]) {
    await page.evaluate((t) => document.documentElement.setAttribute("data-theme", t), theme);
    const colors = await page.evaluate(() => {
      const cs = getComputedStyle(document.documentElement);
      const get = (n) => cs.getPropertyValue(n).trim();
      return { surface: get("--md-sys-color-surface"), cats: [1, 2, 3, 4, 5, 6, 7, 8].map((i) => get(`--seetok-cat-${i}`)) };
    });
    for (const c of colors.cats) expect(contrast(c, colors.surface), `${c} on ${theme}`).toBeGreaterThanOrEqual(3);
  }
});

test("accessibility: no critical axe violation", async ({ page }) => {
  await guard(page);
  await page.goto(URL);
  await expect(page.locator(".kpi .label", { hasText: "Total tokens" })).toBeVisible();
  const res = await new AxeBuilder({ page }).analyze();
  const critical = res.violations.filter((v) => v.impact === "critical");
  expect(critical.map((v) => v.id)).toEqual([]);
  // The export dialog (checkbox with its label, buttons).
  await page.getByRole("button", { name: "Export this view as JSON" }).click();
  await expect(page.getByRole("checkbox", { name: /Anonymize/ })).toBeVisible();
  const dlg = await new AxeBuilder({ page }).include("dialog").analyze();
  expect(dlg.violations.filter((v) => v.impact === "critical" || v.impact === "serious").map((v) => v.id)).toEqual([]);
});
