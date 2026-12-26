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

  test("every stat is either a column or in the dropdown", async ({ page }) => {
    const fixed = page.getByTestId("sessionInfoFixed");
    const options = page
      .getByTestId("sessionInfoSelect")
      .getByRole("option", { includeHidden: true });

    // narrow: the dropdown holds all stats
    await page.setViewportSize({ width: 400, height: 900 });
    await page.goto("/");
    await expect(fixed).toHaveCount(0);
    // duration and solar, plus charged and solar for 24h and 7d
    await expect(options).toHaveCount(6);

    // some, but not all stats fit: the columns are gone from the dropdown.
    // Names repeat across the groups (e.g. solar), so compare counts
    await page.setViewportSize({ width: 700, height: 900 });
    await expect(fixed.first()).toBeVisible();
    const columns = await fixed.count();
    expect(columns).toBeLessThan(6);
    await expect(options).toHaveCount(6 - columns);
  });
});
