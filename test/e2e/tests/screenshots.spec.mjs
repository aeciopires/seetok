// SPDX-License-Identifier: GPL-3.0-only
// make screenshots: every view in both themes (fixture data only) and PNG
// exports of the logo. Tagged @screenshots; skipped in the normal e2e run.
import { test, expect } from "@playwright/test";
import { guard, VIEWS } from "./helpers.mjs";

const URL = "file:///src/test/e2e/.work/seetok.html";
const OUT = "/src/docs/images";

test.describe("@screenshots", () => {
  test.skip(!process.env.SEETOK_SCREENSHOTS, "run with: make screenshots");

  for (const theme of ["dark", "light"]) {
    test(`views ${theme} @screenshots`, async ({ page }) => {
      await guard(page);
      await page.setViewportSize({ width: 1400, height: 1000 });
      await page.goto(URL + "#p=all");
      await page.evaluate((t) => localStorage.setItem("seetok-theme", t), theme);
      await page.reload();
      await expect(page.locator(".kpi").first()).toBeVisible();
      for (const v of VIEWS) {
        await page.getByRole("navigation", { name: "Views" }).getByRole("button", { name: v, exact: true }).click();
        await page.screenshot({ path: `${OUT}/${v.toLowerCase()}-${theme}.png`, fullPage: true });
      }
    });
  }

  test("logo PNG exports @screenshots", async ({ page }) => {
    for (const size of [16, 32, 128, 512]) {
      const file = size <= 32 ? "favicon.svg" : "icon.svg";
      await page.setViewportSize({ width: size, height: size });
      await page.goto(`file:///src/web/${file}`);
      await page.screenshot({ path: `/src/docs/logo/seetok-icon-${size}.png`, omitBackground: true });
    }
  });
});
