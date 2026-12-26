import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";

test.use({ baseURL: baseUrl() });

test.beforeAll(async () => {
  await start("basics.evcc.yaml");
});
test.afterAll(async () => {
  await stop();
});

test.describe("session info layout", async () => {
  test("narrow card shows a single stat with dropdown", async ({ page }) => {
    await page.setViewportSize({ width: 400, height: 900 });
    await page.goto("/");

    await expect(page.getByTestId("sessionInfoFixed")).toHaveCount(0);
    await expect(page.getByTestId("sessionInfoSelect")).toHaveCount(1);
    await expect(page.getByTestId("sessionInfoLabel")).toContainText("Duration");
  });

  test("wide card shows several stats side by side", async ({ page }) => {
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.goto("/");

    const fixed = page.getByTestId("sessionInfoFixed");
    await expect(fixed.first()).toBeVisible();
    await expect(fixed.first()).toContainText("Duration");
    expect(await fixed.count()).toBeGreaterThan(1);
  });

  test("layout follows the width of the card", async ({ page }) => {
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.goto("/");
    await expect(page.getByTestId("sessionInfoFixed").first()).toBeVisible();

    // shrinking moves everything back into the dropdown
    await page.setViewportSize({ width: 400, height: 900 });
    await expect(page.getByTestId("sessionInfoFixed")).toHaveCount(0);
    await expect(page.getByTestId("sessionInfoSelect")).toHaveCount(1);

    // and growing shows the stats again
    await page.setViewportSize({ width: 1400, height: 900 });
    await expect(page.getByTestId("sessionInfoFixed").first()).toBeVisible();
  });

  test("stats in the dropdown are not shown twice", async ({ page }) => {
    // a width where some, but not all stats fit
    await page.setViewportSize({ width: 700, height: 900 });
    await page.goto("/");

    const select = page.getByTestId("sessionInfoSelect");
    await expect(page.getByTestId("sessionInfoFixed").first()).toBeVisible();
    await expect(select).toHaveCount(1);

    const fixed = await page.getByTestId("sessionInfoFixed").allInnerTexts();
    const options = await select.getByRole("option", { includeHidden: true }).allInnerTexts();
    for (const text of fixed) {
      const label = text.split("\n")[0]!.trim();
      expect(options.map((o) => o.toLowerCase())).not.toContain(label.toLowerCase());
    }
  });
});
