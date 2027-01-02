import { test, expect, type Page } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import {
  editorClear,
  editorPaste,
  expectModalHidden,
  expectModalVisible,
  holdRequest,
  holdResponse,
} from "./utils";

const CONFIG_GRID_ONLY = "config-grid-only.evcc.yaml";
const CONFIG_BASICS = "basics.evcc.yaml";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

async function createAdditionalMeter(page: Page, title: string, power: string) {
  const modal = page.getByTestId("meter-modal");

  await page.getByRole("button", { name: "Add additional meter" }).click();
  await expectModalVisible(modal);
  await modal.getByLabel("Title").fill(title);
  await modal.getByLabel("Manufacturer").selectOption("Demo meter");
  await modal.getByLabel("Power").fill(power);
  await modal.getByRole("button", { name: "Save" }).click();
  await expectModalHidden(modal);
}

test.describe("ext meter", async () => {
  test.beforeEach(async () => {
    await start(CONFIG_GRID_ONLY);
  });
  test.afterEach(async () => {
    await stop();
  });

  test("add before page is loaded", async ({ page }) => {
    await page.goto("/#/config");
    await createAdditionalMeter(page, "Heat pump", "1000");
    await expect(page.getByTestId("ext")).toHaveCount(1);

    // first request of the page
    const load = await holdRequest(page, "GET", /config\/devices\/vehicle$/);
    const assign = await holdRequest(page, "PUT", /config\/site$/);
    await page.reload();
    await load.arrived;
    await createAdditionalMeter(page, "Pool pump", "500");
    await assign.arrived;

    // page does not wait for the assignment
    const loaded = page.waitForResponse(/config\/dirty$/);
    await load.release();
    await loaded;
    await assign.release();
    await expect(page.getByTestId("ext")).toContainText(["Heat pump", "Pool pump"]);
  });

  test("late page load keeps new meter", async ({ page }) => {
    const load = await holdResponse(page, "GET", /config\/site$/);
    await page.goto("/#/config");
    await load.arrived;
    await createAdditionalMeter(page, "Heat pump", "1000");
    await expect(page.getByTestId("ext")).toHaveCount(1);
    const loaded = page.waitForResponse(/config\/loadpoints$/);
    await load.release();
    await loaded;
    await expect(page.getByTestId("ext")).toHaveCount(1);
  });

  test("existing meters survive failed load", async ({ page }) => {
    await page.goto("/#/config");
    await createAdditionalMeter(page, "Heat pump", "1000");
    await expect(page.getByTestId("ext")).toHaveCount(1);

    const load = await holdRequest(page, "GET", /config\/devices\/vehicle$/);
    await page.reload();
    await load.arrived;
    await page.route("**/api/config/site", (route) =>
      route.request().method() === "GET" ? route.fulfill({ status: 500 }) : route.fallback()
    );
    const failed = page.waitForResponse((res) => res.status() === 500);
    await createAdditionalMeter(page, "Pool pump", "500");
    await failed;
    await page.unrouteAll({ behavior: "ignoreErrors" });

    // next change is not affected
    await createAdditionalMeter(page, "Sauna", "500");
    await expect(page.getByTestId("ext")).toContainText(["Heat pump", "Sauna"]);
    await page.reload();
    await expect(page.getByTestId("ext")).toContainText(["Heat pump", "Sauna"]);
  });

  test("late response keeps second new meter", async ({ page }) => {
    const loaded = page.waitForResponse(/config\/dirty$/);
    await page.goto("/#/config");
    await loaded;
    const load = await holdResponse(page, "GET", /config\/site$/);
    await createAdditionalMeter(page, "Heat pump", "1000");
    await load.arrived;
    await createAdditionalMeter(page, "Pool pump", "500");
    await load.release();
    await expect(page.getByTestId("ext")).toContainText(["Heat pump", "Pool pump"]);
    await page.reload();
    await expect(page.getByTestId("ext")).toContainText(["Heat pump", "Pool pump"]);
  });

  test("new meter is assigned if another one is deleted meanwhile", async ({ page }) => {
    await page.goto("/#/config");
    await createAdditionalMeter(page, "Heat pump", "1000");
    const ext = page.getByTestId("ext");
    await expect(ext).toHaveCount(1);
    const dirty = page.waitForResponse(/config\/dirty$/);
    await page.reload();
    await dirty;

    const load = await holdResponse(page, "GET", /config\/site$/);
    await createAdditionalMeter(page, "Pool pump", "500");
    await load.arrived;
    await ext.first().getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("meter-modal");
    await modal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(modal);
    await load.release();
    await expect(ext).toContainText(["Pool pump"]);
    await expect(page.getByText(/PUT .*config\/site/)).toHaveCount(0);
    await page.reload();
    await expect(ext).toHaveCount(1);
    await expect(ext).toContainText("Pool pump");
  });

  test("rejected assignment is reported", async ({ page }) => {
    await page.goto("/#/config");
    await page.route("**/api/config/site", (route) =>
      route.request().method() === "PUT"
        ? route.fulfill({ status: 400, json: { error: "rejected" } })
        : route.fallback()
    );
    await createAdditionalMeter(page, "Heat pump", "1000");
    await expect(page.getByText(/PUT .*config\/site/)).toHaveCount(1);
  });

  test("template-based ext meter", async ({ page }) => {
    await page.goto("/#/config");
    await expect(page.getByTestId("ext")).toHaveCount(0);

    // additional meter flow: opens ext modal directly, usage defaults to charge
    await page.getByRole("button", { name: "Add additional meter" }).click();
    const meterModal = page.getByTestId("meter-modal");
    await expectModalVisible(meterModal);

    await expect(meterModal.getByLabel("Usage")).toHaveValue("charge");

    await meterModal.getByLabel("Usage").selectOption("battery");
    await meterModal.getByLabel("Manufacturer").selectOption("Demo battery");
    await expect(meterModal.getByLabel("Charge")).toBeVisible();
    await meterModal.getByLabel("Title").fill("House battery");
    await meterModal.getByLabel("Charge").fill("75");

    const testResult = meterModal.getByTestId("test-result");
    await testResult.getByRole("link", { name: "validate" }).click();
    await expect(testResult).toContainText("Status: successful");
    await expect(testResult).toContainText("75.0%");

    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);

    await expect(page.getByTestId("ext")).toHaveCount(1);
    await expect(page.getByTestId("ext")).toContainText("House battery");

    await restart(CONFIG_GRID_ONLY);
    await page.reload();
    await expect(page.getByTestId("ext")).toHaveCount(1);

    await page.getByTestId("ext").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(meterModal);
    await expect(meterModal.getByLabel("Title")).toHaveValue("House battery");
    await expect(meterModal.getByLabel("Usage")).toBeDisabled();
    await expect(meterModal.getByLabel("Manufacturer")).toBeDisabled();

    await meterModal.getByLabel("Charge").clear();
    await meterModal.getByLabel("Charge").fill("85");
    await testResult.getByRole("link", { name: "validate" }).click();
    await expect(testResult).toContainText("85.0%");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);

    await page.getByTestId("ext").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(meterModal);
    await expect(meterModal.getByLabel("Charge")).toHaveValue("85");

    await meterModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(meterModal);
    await expect(page.getByTestId("ext")).toHaveCount(0);

    await restart(CONFIG_GRID_ONLY);
    await page.reload();
    await expect(page.getByTestId("ext")).toHaveCount(0);
    await expect(page.getByTestId("fatal-error")).not.toBeVisible();
  });

  test("convert charge ext meter to consumer", async ({ page }) => {
    await page.goto("/#/config");
    await expect(page.getByTestId("ext")).toHaveCount(0);
    await expect(page.getByTestId("consumer")).toHaveCount(0);

    // additional meter defaults to usage charge
    await createAdditionalMeter(page, "Fridge", "150");
    await expect(page.getByTestId("ext")).toHaveCount(1);

    const meterModal = page.getByTestId("meter-modal");
    await page.getByTestId("ext").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(meterModal);

    page.once("dialog", (dialog) => dialog.accept());
    await meterModal.getByRole("button", { name: "Convert to consumer" }).click();
    await expectModalHidden(meterModal);

    // moved from additional meters into consumers
    await expect(page.getByTestId("ext")).toHaveCount(0);
    await expect(page.getByTestId("consumer")).toHaveCount(1);
    await expect(page.getByTestId("consumer")).toContainText("Fridge");

    // persists across restart (history reconciled on boot)
    await restart(CONFIG_GRID_ONLY);
    await page.reload();
    await expect(page.getByTestId("ext")).toHaveCount(0);
    await expect(page.getByTestId("consumer")).toHaveCount(1);
    await expect(page.getByTestId("consumer")).toContainText("Fridge");
    await expect(page.getByTestId("fatal-error")).not.toBeVisible();
  });

  test("convert option hidden for non-charge ext meter", async ({ page }) => {
    await page.goto("/#/config");

    await page.getByRole("button", { name: "Add additional meter" }).click();
    const meterModal = page.getByTestId("meter-modal");
    await expectModalVisible(meterModal);

    await meterModal.getByLabel("Usage").selectOption("battery");
    await meterModal.getByLabel("Manufacturer").selectOption("Demo battery");
    await meterModal.getByLabel("Title").fill("House battery");
    await meterModal.getByLabel("Charge").fill("75");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);

    await page.getByTestId("ext").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(meterModal);
    await expect(meterModal.getByRole("button", { name: "Convert to consumer" })).toHaveCount(0);
  });

  test("switch from template to custom ext meter", async ({ page }) => {
    await page.goto("/#/config");

    await page.getByRole("button", { name: "Add additional meter" }).click();
    const meterModal = page.getByTestId("meter-modal");
    await expectModalVisible(meterModal);

    await meterModal.getByLabel("Title").fill("Custom ext meter");
    await meterModal.getByLabel("Usage").selectOption("pv");

    // switch to an in-beteen template to ensure we dont leak values
    await meterModal.getByLabel("Manufacturer").selectOption("SunSpec Hybrid Inverter");
    await expect(meterModal.getByLabel("IP address or hostname")).toBeVisible();

    await meterModal.getByLabel("Manufacturer").selectOption("User-defined device");

    const editor = meterModal.getByTestId("yaml-editor");
    await expect(editor).toContainText("power: # current power");

    const testResult = meterModal.getByTestId("test-result");
    await testResult.getByRole("link", { name: "validate" }).click();
    await expect(testResult).toContainText("Status: successful");
    await expect(testResult).toContainText("1.0 kW");

    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);

    await expect(page.getByTestId("ext")).toHaveCount(1);
    await expect(page.getByTestId("ext")).toContainText("Custom ext meter");

    await restart(CONFIG_GRID_ONLY);
    await page.reload();
    await expect(page.getByTestId("ext")).toHaveCount(1);

    await page.getByTestId("ext").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(meterModal);
    await expect(meterModal.getByLabel("Title")).toHaveValue("Custom ext meter");
    await expect(meterModal.getByLabel("Usage")).toBeDisabled();
    await expect(meterModal.getByLabel("Manufacturer")).toHaveValue("User-defined device");

    await expect(editor).toContainText("value: 1000 # W");

    await editorClear(editor);
    await editorPaste(
      editor,
      page,
      `power:
  source: const
  value: 2000 # W`
    );

    await testResult.getByRole("link", { name: "validate" }).click();
    await expect(testResult).toContainText("Status: successful");
    await expect(testResult).toContainText("2.0 kW");

    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);

    await page.getByTestId("ext").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(meterModal);
    await expect(editor).toContainText("value: 2000 # W");

    await meterModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(meterModal);
    await expect(page.getByTestId("ext")).toHaveCount(0);

    await restart(CONFIG_GRID_ONLY);
    await page.reload();
    await expect(page.getByTestId("ext")).toHaveCount(0);
  });
});

test.describe("ext meter order", async () => {
  test.beforeEach(async () => {
    await start(CONFIG_BASICS);
  });
  test.afterEach(async () => {
    await stop();
  });

  test("ensure order is preserved", async ({ page }) => {
    await page.goto("/#/config");
    await expect(page.getByTestId("ext")).toHaveCount(0);

    // Create meters
    await createAdditionalMeter(page, "Meter 1", "10");
    await createAdditionalMeter(page, "Meter 2", "20");
    await createAdditionalMeter(page, "Meter 3", "30");

    // Verify order in config UI
    const extMeters = page.getByTestId("ext");
    await expect(extMeters).toHaveCount(3);
    await expect(extMeters.nth(0)).toContainText("Meter 1");
    await expect(extMeters.nth(1)).toContainText("Meter 2");
    await expect(extMeters.nth(2)).toContainText("Meter 3");

    // Restart and check order is preserved in both UIs
    await restart(CONFIG_BASICS);

    // Check config UI, reload to reconnect websocket
    await page.reload();
    await expect(extMeters).toHaveCount(3);
    await expect(extMeters.nth(0)).toContainText("Meter 1");
    await expect(extMeters.nth(1)).toContainText("Meter 2");
    await expect(extMeters.nth(2)).toContainText("Meter 3");
  });
});
