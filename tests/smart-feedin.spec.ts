import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalHidden, expectModalVisible } from "./utils";

const CONFIG = "smart-feedin.evcc.yaml";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

test.beforeEach(async () => {
  await start(CONFIG);
});

test.afterEach(async () => {
  await stop();
});

test.describe("smart feed-in priority", async () => {
  test("no limit, normal charging", async ({ page }) => {
    await page.goto("/");
    await expect(page.getByTestId("vehicle-status-smartfeedinpriority")).not.toBeVisible();
  });

  test("feed-in above threshold, pause charging", async ({ page }) => {
    await page.goto("/");
    const lp = page.getByTestId("loadpoint").first();

    // set limit
    await lp.getByTestId("loadpoint-settings-button").nth(1).click();
    const modal = page.getByTestId("loadpoint-settings-modal").first();
    await expectModalVisible(modal);
    await modal.getByLabel("Enable limit").check();
    await modal.getByLabel("Feed-in limit").selectOption("≥ 10.0 ct/kWh");
    await expect(modal.getByTestId("active-hours")).toHaveText(["Paused", "96 hr"].join(""));
    await modal.getByLabel("Close").click();
    await expectModalHidden(modal);

    // check status
    await expect(lp.getByTestId("vehicle-status-smartfeedinpriority")).toBeVisible();
    await expect(lp.getByTestId("vehicle-status-smartfeedinpriority")).toContainText("≥ 10.0 ct");

    // remove limit
    await lp.getByTestId("loadpoint-settings-button").nth(1).click();
    await expectModalVisible(modal);
    await modal.getByLabel("Enable limit").uncheck();
    await modal.getByLabel("Close").click();
    await expectModalHidden(modal);

    // check status
    await expect(lp.getByTestId("vehicle-status-smartfeedinpriority")).not.toBeVisible();
  });

  test("always charge, reduce instead of pause", async ({ page }) => {
    await page.goto("/");
    const lp = page.getByTestId("loadpoint").first();

    await lp.getByTestId("mode").getByRole("button", { name: "Always charge" }).click();
    await lp.getByTestId("always-charge-dropdown").getByRole("switch").check();

    await lp.getByTestId("loadpoint-settings-button").nth(1).click();
    const modal = page.getByTestId("loadpoint-settings-modal").first();
    await expectModalVisible(modal);
    await modal.getByLabel("Enable limit").check();
    await modal.getByLabel("Feed-in limit").selectOption("≥ 10.0 ct/kWh");
    await expect(modal.getByTestId("active-hours")).toHaveText(["Reduced", "96 hr"].join(""));
    await expect(modal).toContainText("Charging does not pause while “Always charge” is on.");
  });

  test("apply to all waits until the selected limit is saved", async ({ page }) => {
    await page.route(/\/loadpoints\/1\/smartfeedinprioritylimit\/0\.1$/, async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 1000));
      await route.continue();
    });
    await page.goto("/");
    const lp1 = page.getByTestId("loadpoint").first();
    const lp2 = page.getByTestId("loadpoint").last();
    await lp1.getByTestId("loadpoint-settings-button").nth(1).click();
    const modal = page.getByTestId("loadpoint-settings-modal").first();
    await expectModalVisible(modal);
    await modal.getByLabel("Enable limit").check();
    await modal.getByLabel("Feed-in limit").selectOption("≥ 10.0 ct/kWh");
    await modal.getByRole("button", { name: "Apply everywhere?" }).click();
    await modal.getByLabel("Close").click();
    await expectModalHidden(modal);

    await expect(lp1.getByTestId("vehicle-status-smartfeedinpriority")).toContainText("≥ 10.0 ct");
    await expect(lp2.getByTestId("vehicle-status-smartfeedinpriority")).toContainText("≥ 10.0 ct");
  });

  test("apply to all is not offered after external change", async ({ page }) => {
    await page.goto("/");
    const lp1 = page.getByTestId("loadpoint").first();
    const lp2 = page.getByTestId("loadpoint").last();
    await lp1.getByTestId("loadpoint-settings-button").nth(1).click();
    const modal = page.getByTestId("loadpoint-settings-modal").first();
    await expectModalVisible(modal);
    await modal.getByLabel("Enable limit").check();
    await modal.getByLabel("Feed-in limit").selectOption("≥ 10.0 ct/kWh");
    const applyToAll = modal.getByRole("button", { name: "Apply everywhere?" });
    await expect(applyToAll).toBeVisible();

    // another client changes the limit
    const url = "/api/loadpoints/1/smartfeedinprioritylimit/0.2";
    await expect(await page.request.post(url)).toBeOK();
    await expect(modal.getByLabel("Feed-in limit")).toHaveValue("0.2");
    await expect(applyToAll).not.toBeVisible();
    await modal.getByLabel("Close").click();
    await expectModalHidden(modal);

    await expect(lp1.getByTestId("vehicle-status-smartfeedinpriority")).toContainText("≥ 20.0 ct");
    await expect(lp2.getByTestId("vehicle-status-smartfeedinpriority")).not.toBeVisible();
  });

  test("feed-in apply to all loadpoints", async ({ page }) => {
    await page.goto("/");
    const lp1 = page.getByTestId("loadpoint").first();
    const lp2 = page.getByTestId("loadpoint").last();
    await lp1.getByTestId("loadpoint-settings-button").nth(1).click();
    const modal1 = page.getByTestId("loadpoint-settings-modal").first();
    await expectModalVisible(modal1);
    await modal1.getByLabel("Enable limit").check();
    await modal1.getByLabel("Feed-in limit").selectOption("≥ 10.0 ct/kWh");
    await expect(modal1.getByTestId("active-hours")).toHaveText(["Paused", "96 hr"].join(""));
    await modal1.getByRole("button", { name: "Apply everywhere?" }).click();
    await modal1.getByLabel("Close").click();
    await expectModalHidden(modal1);

    // check lp1, lp2 status
    await expect(lp1.getByTestId("vehicle-status-smartfeedinpriority")).toBeVisible();
    await expect(lp1.getByTestId("vehicle-status-smartfeedinpriority")).toContainText("≥ 10.0 ct");
    await expect(lp2.getByTestId("vehicle-status-smartfeedinpriority")).toBeVisible();
    await expect(lp2.getByTestId("vehicle-status-smartfeedinpriority")).toContainText("≥ 10.0 ct");

    // check lp2 setting
    await lp2.getByTestId("loadpoint-settings-button").nth(1).click();
    const modal2 = page.getByTestId("loadpoint-settings-modal").last();
    await expectModalVisible(modal2);
    await expect(modal2.getByLabel("Feed-in limit")).toHaveValue("0.1");
  });
});
