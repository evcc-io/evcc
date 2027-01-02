import { test, expect, type Locator, type Page } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";

test.use({ baseURL: baseUrl() });

test.beforeEach(async ({ page }) => {
  // slow meter, so the server confirms a limit with a delay
  await start("limit-slider.evcc.yaml");
  await page.goto("/");
  await expect(page.getByRole("slider")).toHaveValue("100");
});
test.afterEach(async () => {
  await stop();
});

async function drag(slider: Locator, from: number, to: number) {
  const { x, y, width, height } = (await slider.boundingBox())!;
  const mouse = slider.page().mouse;
  await mouse.move(x + (width * from) / 100, y + height / 2);
  await mouse.down();
  await mouse.move(x + (width * to) / 100, y + height / 2, { steps: 5 });
  await mouse.up();
}

async function expectSaved(page: Page, value: string) {
  // new status shows that the server has processed the limit as well
  await page.getByRole("button", { name: "Fast" }).click();
  await expect(page.getByTestId("vehicle-status-charger")).toContainText("Waiting for vehicle");
  await page.reload();
  await expect(page.getByRole("slider")).toHaveValue(value);
}

test.describe("limit slider", async () => {
  test("drag and quickly drag back", async ({ page }) => {
    const slider = page.getByRole("slider");
    await drag(slider, 100, 60);
    await expect(slider).toHaveValue("60");
    await drag(slider, 60, 100);
    await expect(slider).toHaveValue("100");

    await expectSaved(page, "100");
  });

  test("drag below minimum", async ({ page }) => {
    const slider = page.getByRole("slider");
    await drag(slider, 100, 0);
    await expect(slider).toHaveValue("5");

    await expectSaved(page, "5");
  });

  test("arrow keys", async ({ page }) => {
    const slider = page.getByRole("slider");
    await slider.press("ArrowLeft");
    await expect(slider).toHaveValue("95");

    await expectSaved(page, "95");
  });
});
