import { test, expect } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import {
  editorClear,
  editorPaste,
  expectModalHidden,
  expectModalVisible,
  holdResponse,
} from "./utils";

const CONFIG_WITH_VEHICLE = "config-with-vehicle.evcc.yaml";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

test.afterEach(async () => {
  await stop();
});

const GENERIC_VEHICLE = "Generic vehicle (without API)";

test.describe("vehicles", async () => {
  test("late response of previous vehicle is ignored", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const vehicles = page.getByTestId("vehicle");
    const vehicleModal = page.getByTestId("vehicle-modal");

    for (const title of ["Green Car", "Yellow Van"]) {
      await page.getByTestId("add-vehicle").click();
      await expectModalVisible(vehicleModal);
      await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
      await vehicleModal.getByLabel("Title").fill(title);
      await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
      await expectModalHidden(vehicleModal);
    }
    await expect(vehicles).toHaveCount(2);

    // the first vehicle answers after the second one was opened
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    const firstVehicle = "**/api/config/devices/vehicle/1";
    await page.route(firstVehicle, async (route) => {
      await held;
      await route.continue();
    });

    await vehicles.nth(0).getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(vehicleModal);
    await vehicles.nth(1).getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await expect(vehicleModal.getByLabel("Title")).toHaveValue("Yellow Van");

    const response = page.waitForResponse(firstVehicle);
    release();
    await (await response).finished();
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    await expect(vehicles.nth(0)).toContainText("Green Car");
    await expect(vehicles.nth(1)).toContainText("Yellow Van");
  });

  test("late response of previous opening is ignored", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const vehicle = page.getByTestId("vehicle");
    const vehicleModal = page.getByTestId("vehicle-modal");
    const title = vehicleModal.getByLabel("Title");

    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await title.fill("Green Car");
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    // only the first opening is slow
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    const vehicleConfig = "**/api/config/devices/vehicle/1";
    await page.route(
      vehicleConfig,
      async (route) => {
        await held;
        await route.continue();
      },
      { times: 1 }
    );

    await vehicle.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(vehicleModal);
    await vehicle.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await expect(title).toHaveValue("Green Car");
    await title.fill("Yellow Van");

    const response = page.waitForResponse(vehicleConfig);
    release();
    await (await response).finished();
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    await expect(vehicle).toContainText("Yellow Van");
  });

  test("create, edit and delete vehicles", async ({ page }) => {
    await start();

    await page.goto("/#/config");

    await expect(page.getByTestId("vehicle")).toHaveCount(0);
    const vehicleModal = page.getByTestId("vehicle-modal");

    // create #1
    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await vehicleModal.getByLabel("Title").fill("Green Car");
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    await expect(page.getByTestId("vehicle")).toHaveCount(1);

    // create #2
    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await vehicleModal.getByLabel("Title").fill("Yellow Van");
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    await expect(page.getByTestId("vehicle")).toHaveCount(2);
    await expect(page.getByTestId("vehicle").nth(0)).toHaveText(/Green Car/);
    await expect(page.getByTestId("vehicle").nth(1)).toHaveText(/Yellow Van/);

    // edit #1
    await page.getByTestId("vehicle").nth(0).getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await expect(vehicleModal.getByLabel("Title")).toHaveValue("Green Car");
    await vehicleModal.getByLabel("Title").fill("Fancy Car");
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);
    await expect(page.getByTestId("vehicle")).toHaveCount(2);
    await expect(page.getByTestId("vehicle").nth(0)).toHaveText(/Fancy Car/);

    // delete #1
    await page.getByTestId("vehicle").nth(0).getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(vehicleModal);

    await expect(page.getByTestId("vehicle")).toHaveCount(1);
    await expect(page.getByTestId("vehicle").nth(0)).toHaveText(/Yellow Van/);

    // delete #2
    await page.getByTestId("vehicle").nth(0).getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(vehicleModal);

    await expect(page.getByTestId("vehicle")).toHaveCount(0);
  });

  test("older response does not replace saved values", async ({ page }) => {
    await start();
    const data = { type: "template", template: "offline", title: "Green Car" };
    expect((await page.request.post("/api/config/devices/vehicle", { data })).ok()).toBe(true);
    const modal = page.getByTestId("vehicle-modal");
    const title = modal.getByLabel("Title");
    const vehicle = page.getByTestId("vehicle");
    const edit = vehicle.getByRole("button", { name: "edit" });
    const path = /config\/devices\/vehicle\/\d+$/;
    const older = await holdResponse(page, "GET", path);
    await page.goto("/#/config");

    await edit.click();
    await older.arrived;
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    await edit.click();
    await expect(title).toHaveValue("Green Car");
    await title.fill("Blue Car");
    await modal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(modal);
    await expect(vehicle).toContainText("Blue Car");

    // dialog loads twice when opened
    const newer = await holdResponse(page, "GET", path, 2);
    await edit.click();
    await newer.arrived;
    await older.release();
    await newer.release();
    await expect(title).toHaveValue("Blue Car");
  });

  test("prevent accidental dismiss with unsaved changes", async ({ page }) => {
    await start();

    await page.goto("/#/config");
    const vehicleModal = page.getByTestId("vehicle-modal");

    // clean: backdrop click closes
    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.click({ position: { x: 10, y: 10 } });
    await expectModalHidden(vehicleModal);

    // dirty: backdrop click and ESC keep modal open
    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await vehicleModal.getByLabel("Title").fill("Green Car");
    await vehicleModal.click({ position: { x: 10, y: 10 } });
    await expectModalVisible(vehicleModal);
    await page.keyboard.press("Escape");
    await expectModalVisible(vehicleModal);

    // close button works while dirty
    await vehicleModal.getByLabel("Close").click();
    await expectModalHidden(vehicleModal);
  });

  test("config should survive restart", async ({ page }) => {
    await start();

    await page.goto("/#/config");

    await expect(page.getByTestId("vehicle")).toHaveCount(0);
    const vehicleModal = page.getByTestId("vehicle-modal");

    // create #1 & #2
    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await vehicleModal.getByLabel("Title").fill("Green Car");
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await vehicleModal.getByLabel("Title").fill("Yellow Van");
    await vehicleModal.getByLabel("car").click();
    await vehicleModal.getByLabel("van").check();
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    await expect(page.getByTestId("vehicle")).toHaveCount(2);

    // restart evcc
    await restart();
    await page.reload();

    await expect(page.getByTestId("vehicle")).toHaveCount(2);
    await expect(page.getByTestId("vehicle").nth(0)).toHaveText(/Green Car/);
    await expect(page.getByTestId("vehicle").nth(1)).toHaveText(/Yellow Van/);
  });

  test("mixed config (yaml + db)", async ({ page }) => {
    await start(CONFIG_WITH_VEHICLE);

    await page.goto("/#/config");

    await expect(page.getByTestId("vehicle")).toHaveCount(1);
    const vehicleModal = page.getByTestId("vehicle-modal");

    // create #2
    await page.getByTestId("add-vehicle").click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await vehicleModal.getByLabel("Title").fill("Green Car");
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);

    await expect(page.getByTestId("vehicle")).toHaveCount(2);
    await expect(page.getByTestId("vehicle").nth(0)).toHaveText(/YAML Bike/);
    await expect(page.getByTestId("vehicle").nth(1)).toHaveText(/Green Car/);
  });

  test("advanced fields", async ({ page }) => {
    await start();

    await page.goto("/#/config");

    await page.getByTestId("add-vehicle").click();
    const vehicleModal = page.getByTestId("vehicle-modal");

    // generic
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await expect(vehicleModal.getByLabel("Title")).toBeVisible();
    await expect(vehicleModal.getByLabel("Car")).toBeVisible(); // icon
    await expect(vehicleModal.getByLabel("Battery capacity")).toBeVisible();

    await page.getByRole("button", { name: "Show advanced settings" }).click();
    await expect(vehicleModal.getByLabel("Default charging mode")).not.toBeVisible(); // deprecated
    await expect(vehicleModal.getByLabel("Maximum number of phases")).toBeVisible();
    await expect(vehicleModal.getByLabel("Minimum current")).toBeVisible();
    await expect(vehicleModal.getByLabel("Maximum current")).toBeVisible();
    await expect(vehicleModal.getByLabel("Maximum charging power hint")).toBeVisible();
    await expect(vehicleModal.getByLabel("Priority")).toBeVisible();
    await expect(vehicleModal.getByLabel("RFID identification")).toBeVisible();

    await page.getByRole("button", { name: "Hide advanced settings" }).click();
    await expect(vehicleModal.getByLabel("Maximum number of phases")).not.toBeVisible();

    // polestar data portal template
    await vehicleModal.getByLabel("Manufacturer").selectOption("Polestar");
    await expect(vehicleModal.getByLabel("Client ID")).toBeVisible();
    await expect(vehicleModal.getByLabel("Client Secret")).toBeVisible();
    await expect(vehicleModal.getByLabel("Account ID")).toBeVisible();
    await expect(vehicleModal.getByLabel("Cache optional")).not.toBeVisible();
    await expect(vehicleModal.getByLabel("Default charging mode")).not.toBeVisible();

    await page.getByRole("button", { name: "Show advanced settings" }).click();
    await expect(vehicleModal.getByLabel("Cache optional")).toBeVisible();
    await expect(vehicleModal.getByLabel("Default charging mode")).not.toBeVisible(); // deprecated
  });

  test("migrate deprecated mode property to default mode setting", async ({ page }) => {
    await start("config-one-lp.evcc.yaml", "vehicle-mode-migrate.sql");

    await page.goto("/");

    const lp = page.getByTestId("loadpoint").first();
    await lp.getByTestId("change-vehicle").locator("select").selectOption("Grey Car");

    // migrated mode is applied on vehicle selection
    await expect(lp.getByTestId("mode").getByRole("button", { name: "Fast" })).toHaveClass(
      /active/
    );

    const moreTab = page.getByTestId("tab-more");
    await moreTab.click();
    await moreTab.getByRole("button", { name: "Vehicles" }).click();
    const modal = page.getByTestId("vehicle-settings-modal");
    await expectModalVisible(modal);
    await expect(
      modal.getByRole("group", { name: "Grey Car" }).getByRole("combobox", { name: "Default mode" })
    ).toHaveValue("now");
  });

  test("save and restore rfid identifiers", async ({ page }) => {
    await start();

    await page.goto("/#/config");

    await page.getByTestId("add-vehicle").click();
    const vehicleModal = page.getByTestId("vehicle-modal");

    // generic
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByLabel("Manufacturer").selectOption(GENERIC_VEHICLE);
    await vehicleModal.getByLabel("Title").fill("RFID Car");
    await page.getByRole("button", { name: "Show advanced settings" }).click();
    await vehicleModal.getByLabel("RFID identification").fill("aaa\nbbb \n ccc\n\nddd\n");
    await vehicleModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(vehicleModal);
    await expect(page.getByTestId("restart-needed")).toBeVisible();

    // restart evcc
    await restart();
    await page.reload();

    await expect(page.getByTestId("vehicle")).toHaveCount(1);
    await page.getByTestId("vehicle").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(vehicleModal);
    await vehicleModal.getByRole("button", { name: "Show advanced settings" }).click();
    await expect(vehicleModal.getByLabel("RFID identification")).toHaveValue("aaa\nbbb\nccc\nddd");
    await vehicleModal.getByLabel("Close").click();
    await expectModalHidden(vehicleModal);
    await expect(page.getByTestId("fatal-error")).not.toBeVisible();
  });

  test("user-defined vehicle", async ({ page }) => {
    await start();

    await page.goto("/#/config");

    await page.getByTestId("add-vehicle").click();
    const modal = page.getByTestId("vehicle-modal");
    await expectModalVisible(modal);

    await modal.getByLabel("Manufacturer").selectOption("User-defined device");
    await page.waitForLoadState("networkidle");
    const editor = modal.getByTestId("yaml-editor");
    await expect(editor).toContainText("title: green Honda");

    await editorClear(editor);
    await editorPaste(
      editor,
      page,
      `title: blue Honda
capacity: 12.3
soc:
  source: const
  value: 42`
    );

    const restResult = modal.getByTestId("test-result");
    await expect(restResult).toContainText("Status: unknown");
    await restResult.getByRole("link", { name: "validate" }).click();
    await expect(restResult).toContainText("Status: successful");
    await expect(restResult).toContainText(["Capacity", "12.3 kWh"].join(""));
    await expect(restResult).toContainText(["Charge", "42.0%"].join(""));

    // create
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);
    await expect(page.getByTestId("vehicle")).toHaveCount(1);

    // restart evcc
    await restart();
    await page.reload();

    await expect(page.getByTestId("vehicle")).toHaveCount(1);
    await expect(page.getByTestId("vehicle").nth(0)).toContainText("blue Honda");
    await page.getByTestId("vehicle").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await expect(modal.getByLabel("Manufacturer")).toHaveValue("User-defined device");
    await page.waitForLoadState("networkidle");
    await expect(editor).toContainText("title: blue Honda");

    // update
    await editorClear(editor);
    await editorPaste(
      editor,
      page,
      `title: pink Honda
capacity: 23.4
soc:
  source: const
  value: 32`
    );
    await expect(restResult).toContainText("Status: unknown");
    await restResult.getByRole("link", { name: "validate" }).click();
    await expect(restResult).toContainText("Status: successful");
    await expect(restResult).toContainText(["Capacity", "23.4 kWh"].join(""));
    await expect(restResult).toContainText(["Charge", "32.0%"].join(""));
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);
    await expect(page.getByTestId("vehicle")).toHaveCount(1);
    await expect(page.getByTestId("vehicle").nth(0)).toContainText("pink Honda");

    // delete
    await page.getByTestId("vehicle").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await expect(editor).toContainText("title: pink Honda");
    await modal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(modal);
    await expect(page.getByTestId("vehicle")).toHaveCount(0);

    // restart evcc
    await restart();
    await page.reload();

    await expect(page.getByTestId("vehicle")).toHaveCount(0);
  });
});
