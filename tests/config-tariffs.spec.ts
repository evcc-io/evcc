import { test, expect, type Locator } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import {
  expectModalHidden,
  expectModalVisible,
  editorClear,
  editorPaste,
  holdRequest,
  holdResponse,
} from "./utils";

const CONFIG_WITH_TARIFFS = "config-with-tariffs.evcc.yaml";
const CONFIG_TARIFFS_LEGACY = "tariffs-legacy.sql";

async function deleteTariff(modal: Locator, tariffLocator: Locator, nth?: number): Promise<void> {
  const target = nth !== undefined ? tariffLocator.nth(nth) : tariffLocator;
  await target.getByRole("button", { name: "edit" }).click();
  await expectModalVisible(modal);
  await modal.getByRole("button", { name: "Delete" }).click();
  await expectModalHidden(modal);
}

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

test.afterEach(async () => {
  await stop();
});

test.describe("tariffs", async () => {
  test("tariffs not configured", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    // New configuration section should show with "Add Tariff" button
    await expect(page.getByRole("heading", { name: "Tariffs & forecasts" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Add Tariff" })).toBeVisible();

    // Old tariff card should not be shown
    await expect(page.getByTestId("tariffs-legacy")).not.toBeVisible();
  });

  test("tariffs from yaml ui (legacy)", async ({ page }) => {
    await start(undefined, CONFIG_TARIFFS_LEGACY);
    await page.goto("/#/config");

    await page.getByTestId("tariffs-legacy").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("tariffs-legacy-modal");
    await expectModalVisible(modal);
    await page.waitForLoadState("networkidle");

    // check for new configuration notice
    await expect(modal.getByRole("alert")).toContainText("New tariff configuration available");

    // default content
    const editor = modal.getByTestId("yaml-editor");
    await expect(editor).toContainText("currency: EUR");

    // clear and enter invalid yaml
    await editorClear(editor);
    await editorPaste(editor, page, "foo: bar");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(modal.getByTestId("error")).toContainText("invalid keys: foo");

    // clear and enter valid yaml
    await editorClear(editor);
    await editorPaste(
      editor,
      page,
      `currency: CHF
grid:
  type: fixed
  price: 0.123`
    );

    await page.getByRole("button", { name: "Save" }).click();
    await expect(modal.getByTestId("error")).not.toBeVisible();

    // modal closes
    await expectModalHidden(modal);

    // restart button appears
    const restartButton = await page
      .getByTestId("bottom-banner")
      .getByRole("button", { name: "Restart" });
    await expect(restartButton).toBeVisible();

    await restart();

    // restart done
    await expect(restartButton).not.toBeVisible();

    await expect(page.getByTestId("tariffs-legacy")).toContainText(
      ["Grid import price", "12.3 ct."].join("")
    );
  });

  test("yaml is not saved before it is loaded", async ({ page }) => {
    await start(undefined, CONFIG_TARIFFS_LEGACY);
    const load = await holdRequest(page, "GET", /config\/tariffs$/);
    await page.goto("/#/config");
    await page.getByTestId("tariffs-legacy").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("tariffs-legacy-modal");
    const save = modal.getByRole("button", { name: "Save" });
    await expectModalVisible(modal);
    await load.arrived;
    await expect(save).toBeDisabled();
    await expect(modal.getByTestId("yaml-editor")).toHaveCount(0);

    await load.release();
    await expect(modal.getByTestId("yaml-editor")).toContainText("currency: EUR");
    await expect(save).toBeDisabled();
  });

  test("late yaml response keeps input of reopened dialog", async ({ page }) => {
    await start(undefined, CONFIG_TARIFFS_LEGACY);
    const load = await holdRequest(page, "GET", /config\/tariffs$/);
    await page.goto("/#/config");
    const edit = page.getByTestId("tariffs-legacy").getByRole("button", { name: "edit" });
    await edit.click();
    const modal = page.getByTestId("tariffs-legacy-modal");
    await load.arrived;
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    await edit.click();
    const editor = modal.getByTestId("yaml-editor");
    await expect(editor).toContainText("currency: EUR");
    await editorClear(editor);
    await editorPaste(editor, page, "currency: CHF");
    await load.release();
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);
    await edit.click();
    await expect(editor).toContainText("currency: CHF");
  });

  test("yaml is not saved after a failed load", async ({ page }) => {
    await start(undefined, CONFIG_TARIFFS_LEGACY);
    await page.route("**/api/config/tariffs", (route) => route.fulfill({ status: 500 }), {
      times: 1,
    });
    await page.goto("/#/config");
    const edit = page.getByTestId("tariffs-legacy").getByRole("button", { name: "edit" });
    await edit.click();
    const modal = page.getByTestId("tariffs-legacy-modal");
    const save = modal.getByRole("button", { name: "Save" });
    await expect(modal.getByTestId("error")).toBeVisible();
    await expect(save).toBeDisabled();
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    // works again on next open
    await edit.click();
    const editor = modal.getByTestId("yaml-editor");
    await expect(modal.getByTestId("error")).not.toBeVisible();
    await expect(editor).toContainText("currency: EUR");
    await editorClear(editor);
    await editorPaste(editor, page, "currency: CHF");
    await save.click();
    await expectModalHidden(modal);
  });

  test("tariffs from evcc.yaml", async ({ page }) => {
    await start(CONFIG_WITH_TARIFFS);
    await page.goto("/#/config");

    await expect(page.getByTestId("tariffs-legacy")).toBeVisible();
    await expect(page.getByTestId("tariffs-legacy")).toContainText(
      [
        "Tariffs & forecasts",
        "Grid import price",
        "30.0 öre",
        "Grid export price",
        "-10.0 öre",
        "Grid CO₂",
        "300 g",
        "Solar forecast",
        "Outdoor temperature",
        "15.5°C",
      ].join("")
    );
  });

  test("merged tariff owns its nested tariffs", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const modal = page.getByTestId("tariff-modal");
    const subModal = page.getByTestId("subtariff-modal");
    const tariffGrid = page.getByTestId("tariff-grid");
    const addTariff = page.getByRole("button", { name: "Add tariff" });
    const primary = modal.getByTestId("device-ref-primary");
    const secondary = modal.getByTestId("device-ref-secondary");

    await addTariff.click();
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Add grid import tariff" }).click();
    await modal.getByLabel("Provider").selectOption("Merged tariff");

    // nested tariffs inherit the grid type
    await modal.getByLabel("Primary tariff").click();
    await expectModalVisible(subModal);
    await expect(subModal.getByRole("heading", { name: "Sub tariff" })).toBeVisible();

    // no second nesting level
    await subModal.getByLabel("Provider").selectOption("Merged tariff");
    await expect(
      subModal.getByText("Nesting is limited to one level. Please pick another option.")
    ).toBeVisible();
    await expect(subModal.getByRole("button", { name: "Validate & save" })).toHaveCount(0);

    await subModal.getByLabel("Provider").selectOption("Fixed Price");
    await subModal.getByLabel("Price").fill("30");
    await subModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(subModal);
    await expectModalVisible(modal);
    await expect(primary).toContainText("Fixed Price");

    await modal.getByLabel("Secondary tariff").click();
    await expectModalVisible(subModal);
    await subModal.getByLabel("Provider").selectOption("Fixed Price");
    await subModal.getByLabel("Price").fill("20");
    await subModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(subModal);
    await expectModalVisible(modal);
    await expect(secondary).toContainText("Fixed Price");

    await modal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(modal);
    await expect(tariffGrid).toContainText(["Price", "30.0 ct"].join(""));

    // nested tariffs are not shown as own cards and survive a restart
    await expect(page.getByTestId("tariff-planner")).toHaveCount(0);
    await restart();
    await page.reload();
    await expect(tariffGrid).toContainText(["Price", "30.0 ct"].join(""));

    // deleting the merged tariff removes the nested ones
    await tariffGrid.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(modal);
    await expect(addTariff).toBeVisible();
  });

  test("create, verify, delete all types", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const modal = page.getByTestId("tariff-modal");
    const tariffGrid = page.getByTestId("tariff-grid");
    const tariffFeedin = page.getByTestId("tariff-feedIn");
    const tariffCo2 = page.getByTestId("tariff-co2");
    const tariffSolar = page.getByTestId("tariff-solar");
    const tariffTemperature = page.getByTestId("tariff-temperature");
    const tariffPlanner = page.getByTestId("tariff-planner");
    const addTariff = page.getByRole("button", { name: "Add tariff" });
    const addForecast = page.getByRole("button", { name: "Add forecast" });

    // modal buttons
    const addGridImport = modal.getByRole("button", { name: "Add grid import tariff" });
    const addGridExport = modal.getByRole("button", { name: "Add grid export tariff" });
    const addCo2Forecast = modal.getByRole("button", { name: "Add CO₂ forecast" });
    const addSolarForecast = modal.getByRole("button", { name: "Add solar forecast" });
    const addTemperatureForecast = modal.getByRole("button", {
      name: "Add temperature forecast",
    });
    const addPlannerForecast = modal.getByRole("button", { name: "Add planner forecast" });
    const save = modal.getByRole("button", { name: "Validate & save" });

    // initial state
    await expect(addTariff).toBeVisible();
    await expect(addForecast).toBeVisible();

    // create grid tariff
    await addTariff.click();
    await expectModalVisible(modal);
    await addGridImport.click();
    await modal.getByLabel("Provider").selectOption("Fixed Price");
    await modal.getByLabel("Price").fill("32.1");
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffGrid).toContainText(["Price", "32.1 ct"].join(""));
    await expect(addTariff).toBeVisible();

    // create feedin tariff
    await addTariff.click();
    await expectModalVisible(modal);
    await addGridExport.click();
    await modal.getByLabel("Provider").selectOption("Fixed Price");
    await modal.getByLabel("Price").fill("8.7");
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffFeedin).toContainText(["Price", "8.7 ct"].join(""));
    await expect(addTariff).not.toBeVisible();

    // create CO₂ forecast
    await addForecast.click();
    await expectModalVisible(modal);
    await addCo2Forecast.click();
    await modal.getByLabel("Provider").selectOption("Demo CO₂ Forecast");
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffCo2).toBeVisible();

    // create solar forecast #1
    await addForecast.click();
    await expectModalVisible(modal);
    await addSolarForecast.click();
    await modal.getByLabel("Title").fill("Roof South");
    await modal.getByLabel("Provider").selectOption("Demo PV Forecast");
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffSolar.nth(0)).toContainText("Roof South");

    // create solar forecast #2
    await addForecast.click();
    await expectModalVisible(modal);
    await addSolarForecast.click();
    await modal.getByLabel("Title").fill("Roof West");
    await modal.getByLabel("Provider").selectOption("Demo PV Forecast");
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffSolar.nth(1)).toContainText("Roof West");

    // create temperature forecast
    await addForecast.click();
    await expectModalVisible(modal);
    await addTemperatureForecast.click();
    await modal.getByLabel("Provider").selectOption("Demo Temperature Forecast");
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffTemperature).toContainText("Outdoor temperature");
    await expect(tariffTemperature).toContainText(["Forecast", "10.0°C – 20.0°C"].join(""));

    // create planner forecast
    await addForecast.click();
    await expectModalVisible(modal);
    // co2 and temperature already exist, should not be offered
    await expect(addCo2Forecast).not.toBeVisible();
    await expect(addTemperatureForecast).not.toBeVisible();
    await expect(addSolarForecast).toBeVisible();
    await expect(addPlannerForecast).toBeVisible();
    await addPlannerForecast.click();
    await modal.getByLabel("Provider").selectOption("Demo Market Price");
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffPlanner).toContainText("Price");

    await addForecast.click();
    await expectModalVisible(modal);
    await expect(addPlannerForecast).not.toBeVisible();
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    // restart and verify persistence
    await restart();
    await page.reload();
    await expect(tariffGrid).toBeVisible();
    await expect(tariffGrid).toContainText(["Price", "32.1 ct"].join(""));
    await expect(tariffFeedin).toBeVisible();
    await expect(tariffFeedin).toContainText(["Price", "8.7 ct"].join(""));
    await expect(tariffCo2).toBeVisible();
    await expect(tariffSolar).toHaveCount(2);
    await expect(tariffSolar.nth(0)).toContainText("Roof South");
    await expect(tariffSolar.nth(1)).toContainText("Roof West");
    await expect(tariffTemperature).toBeVisible();
    await expect(tariffTemperature).toContainText("Outdoor temperature");
    await expect(tariffPlanner).toBeVisible();
    await expect(tariffPlanner).toContainText("Price");

    // delete all in reverse order
    await deleteTariff(modal, tariffPlanner);
    await expect(tariffPlanner).toHaveCount(0);
    await deleteTariff(modal, tariffTemperature);
    await expect(tariffTemperature).toHaveCount(0);
    await deleteTariff(modal, tariffSolar, 1);
    await expect(tariffSolar).toHaveCount(1);
    await deleteTariff(modal, tariffSolar, 0);
    await expect(tariffSolar).toHaveCount(0);
    await deleteTariff(modal, tariffCo2);
    await expect(tariffCo2).toHaveCount(0);
    await deleteTariff(modal, tariffFeedin);
    await expect(tariffFeedin).toHaveCount(0);
    await expect(addTariff).toBeVisible();
    await deleteTariff(modal, tariffGrid);
    await expect(tariffGrid).toHaveCount(0);

    // final state: both add buttons visible again
    await expect(addTariff).toBeVisible();
    await expect(addForecast).toBeVisible();

    // deletes must not leave stale refs behind that break the next start
    await restart();
    await page.reload();
    await expect(addTariff).toBeVisible();
    await expect(addForecast).toBeVisible();
  });

  test("add before page is loaded", async ({ page }) => {
    await start();
    const refs: Record<string, string> = {};
    for (const [usage, template] of [
      ["grid", "demo-dynamic-grid"],
      ["solar", "demo-solar-forecast"],
    ] as const) {
      const data = { type: "template", template };
      const res = await page.request.post("/api/config/devices/tariff", { data });
      refs[usage] = (await res.json()).name;
    }
    const data = { grid: refs["grid"], solar: [refs["solar"]] };
    expect((await page.request.put("/api/config/tariff", { data })).ok()).toBe(true);

    // first request of the page
    const load = await holdRequest(page, "GET", /config\/devices\/vehicle$/);
    await page.goto("/#/config");
    await load.arrived;
    const modal = page.getByTestId("tariff-modal");
    await page.getByRole("button", { name: "Add forecast" }).click();
    await modal.getByRole("button", { name: "Add solar forecast" }).click();
    await modal.getByLabel("Title").fill("Second roof");
    await modal.getByLabel("Provider").selectOption("Demo PV Forecast");
    await modal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(modal);
    await expect(page.getByTestId("tariff-grid")).toBeVisible();
    await expect(page.getByTestId("tariff-solar")).toHaveCount(2);
    await load.release();
  });

  test("late response keeps second new tariff", async ({ page }) => {
    await start();
    const loaded = page.waitForResponse(/config\/dirty$/);
    await page.goto("/#/config");
    await loaded;
    const modal = page.getByTestId("tariff-modal");
    const add = async (name: string) => {
      await page.getByRole("button", { name: "Add tariff" }).click();
      await modal.getByRole("button", { name }).click();
      await modal.getByLabel("Price").fill("30");
      await modal.getByRole("button", { name: "Validate & save" }).click();
      await expectModalHidden(modal);
    };
    const load = await holdResponse(page, "GET", /config\/tariff$/);
    await add("Add grid import tariff");
    await load.arrived;
    await add("Add grid export tariff");
    await load.release();
    await expect(page.getByTestId("tariff-grid")).toBeVisible();
    await expect(page.getByTestId("tariff-feedIn")).toBeVisible();
    await page.reload();
    await expect(page.getByTestId("tariff-grid")).toBeVisible();
    await expect(page.getByTestId("tariff-feedIn")).toBeVisible();
  });

  test("new tariff is assigned if another one is deleted meanwhile", async ({ page }) => {
    await start();
    const tariff = { type: "template", template: "demo-solar-forecast" };
    const res = await page.request.post("/api/config/devices/tariff", { data: tariff });
    const data = { solar: [(await res.json()).name] };
    expect((await page.request.put("/api/config/tariff", { data })).ok()).toBe(true);
    const dirty = page.waitForResponse(/config\/dirty$/);
    await page.goto("/#/config");
    await dirty;

    const modal = page.getByTestId("tariff-modal");
    const solar = page.getByTestId("tariff-solar");
    const load = await holdResponse(page, "GET", /config\/tariff$/);
    await page.getByRole("button", { name: "Add forecast" }).click();
    await modal.getByRole("button", { name: "Add solar forecast" }).click();
    await modal.getByLabel("Title").fill("Second roof");
    await modal.getByLabel("Provider").selectOption("Demo PV Forecast");
    await modal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(modal);
    await load.arrived;
    await deleteTariff(modal, solar, 0);
    await load.release();
    await expect(solar).toContainText(["Second roof"]);
    await expect(page.getByText(/PUT .*config\/tariff/)).toHaveCount(0);
    await page.reload();
    await expect(solar).toHaveCount(1);
    await expect(solar).toContainText("Second roof");
  });

  test("currency change", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const tariffModal = page.getByTestId("tariff-modal");
    const tariffGrid = page.getByTestId("tariff-grid");

    // create grid tariff (default EUR)
    await page.getByRole("button", { name: "Add tariff" }).click();
    await expectModalVisible(tariffModal);
    await tariffModal.getByRole("button", { name: "Add grid import tariff" }).click();
    await tariffModal.getByLabel("Provider").selectOption("Fixed Price");
    await tariffModal.getByLabel("Price").fill("32.1");
    await tariffModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(tariffModal);
    await expect(tariffGrid).toContainText(["Price", "32.1 ct"].join(""));

    // change currency to NOK
    await page.getByTestId("generalconfig-site").getByRole("button", { name: "edit" }).click();
    const currencyModal = page.getByTestId("site-modal");
    await expectModalVisible(currencyModal);
    await currencyModal.getByLabel("Currency").selectOption("NOK");
    await expect(
      currencyModal.getByText("Example: Your charging price was 12.2 øre/kWh. You saved kr 20.20.")
    ).toBeVisible();
    await currencyModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(currencyModal);

    // verify
    await expect(tariffGrid).toContainText(["Price", "32.1 øre"].join(""));
  });

  test("time-based tariff (zones)", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const modal = page.getByTestId("tariff-modal");
    const tariffGrid = page.getByTestId("tariff-grid");
    const addTariff = page.getByRole("button", { name: "Add tariff" });
    const addGridImport = modal.getByRole("button", { name: "Add grid import tariff" });
    const save = modal.getByRole("button", { name: "Validate & save" });

    // select time-based tariff template
    await addTariff.click();
    await expectModalVisible(modal);
    await addGridImport.click();
    await modal.getByLabel("Provider").selectOption("Time-based Tariff");
    await modal.getByLabel("Default price").fill("20");

    const addZone = modal.getByRole("button", { name: "Add zone" });
    await expect(addZone).toBeVisible();

    // create intermediate zone with complex constraints
    await addZone.click();
    await modal.getByLabel("Price", { exact: true }).fill("0");
    await modal.getByRole("button", { name: "Months" }).click();
    await modal.getByLabel("Oct").check();
    await modal.getByLabel("Nov").check();
    await modal.getByLabel("Dec").check();
    await modal.getByRole("button", { name: "Months" }).click();
    await modal.getByRole("button", { name: "Weekdays" }).click();
    await modal.getByLabel("Sun").check();
    await modal.getByRole("button", { name: "Weekdays" }).click();
    await modal.getByLabel("From", { exact: true }).fill("01:00");
    await modal.getByLabel("To", { exact: true }).fill("03:00");
    await modal.getByRole("button", { name: "Save", exact: true }).click();

    // verify and delete
    const zones = modal.getByTestId("property-zone");
    await expect(zones).toHaveCount(1);
    await expect(zones.first()).toContainText(["0.0 ct", "Sun, Oct – Dec, 01:00 – 03:00"].join(""));
    await zones.first().getByRole("button", { name: "Remove zone" }).click();
    await expect(zones).toHaveCount(0);

    // create night rate zone
    await addZone.click();
    await modal.getByLabel("Price", { exact: true }).fill("10");
    await modal.getByLabel("From", { exact: true }).fill("00:00");
    await modal.getByLabel("To", { exact: true }).fill("06:00");
    await modal.getByRole("button", { name: "Save", exact: true }).click();
    await expect(zones.first()).toContainText(["10.0 ct", "00:00 – 06:00"].join(""));

    // create peak rate zone
    await addZone.click();
    await modal.getByLabel("Price", { exact: true }).fill("30");
    await modal.getByLabel("From", { exact: true }).fill("16:00");
    await modal.getByLabel("To", { exact: true }).fill("20:00");
    await modal.getByRole("button", { name: "Save", exact: true }).click();

    // verify zones
    await expect(zones).toHaveCount(2);
    await expect(zones.nth(0)).toContainText(["10.0 ct", "00:00 – 06:00"].join(""));
    await expect(zones.nth(1)).toContainText(["30.0 ct", "16:00 – 20:00"].join(""));

    // save and verify
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffGrid).toBeVisible();
    await expect(tariffGrid).toContainText(["Forecast", "10.0 – 30.0 ct"].join(""));
  });

  test("late response of previous template is ignored", async ({ page }) => {
    await start();

    // the preselected fixed price template answers after the one picked by the user
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    const fixedTemplate = /config\/templates\/tariff\?.*name=fixed(&|$)/;
    await page.route(fixedTemplate, async (route) => {
      await held;
      await route.continue();
    });

    await page.goto("/#/config");
    const modal = page.getByTestId("tariff-modal");
    await page.getByRole("button", { name: "Add tariff" }).click();
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Add grid import tariff" }).click();
    await modal.getByLabel("Provider").selectOption("Time-based Tariff");
    await expect(modal.getByLabel("Default price")).toBeVisible();

    const response = page.waitForResponse(fixedTemplate);
    release();
    await (await response).finished();
    await modal.getByRole("button", { name: "Add zone" }).click();
    await expect(modal.getByTestId("property-zone")).toHaveCount(1);
    await expect(modal.getByLabel("Default price")).toBeVisible();
  });

  test("charges zones", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const modal = page.getByTestId("tariff-modal");
    const tariffGrid = page.getByTestId("tariff-grid");
    const save = modal.getByRole("button", { name: "Validate & save" });

    await page.getByRole("button", { name: "Add tariff" }).click();
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Add grid import tariff" }).click();
    await modal.getByLabel("Provider").selectOption("Demo Market Price");

    // expand advanced settings to reveal charges + chargesZones
    await modal.getByRole("button", { name: "Advanced" }).click();
    await expect(modal.getByText("Charges zones")).toBeVisible();

    // base charge applies when no zone matches
    await modal.getByLabel("Charge").fill("20");

    // chargesZones uses the "Charge" label override (not "Price"). Negative
    // values must be accepted to support reduced peak-hour grid fees.
    await modal.getByRole("button", { name: "Add zone" }).click();
    const zoneForm = modal.getByTestId("property-zone");
    await expect(zoneForm.getByLabel("Charge")).toBeVisible();
    await expect(zoneForm.getByLabel("Price")).not.toBeVisible();
    await zoneForm.getByLabel("Charge").fill("-2.5");
    await zoneForm.getByLabel("From", { exact: true }).fill("00:00");
    await zoneForm.getByLabel("To", { exact: true }).fill("06:00");
    await zoneForm.getByRole("button", { name: "Save", exact: true }).click();

    const zones = modal.getByTestId("property-zone");
    await expect(zones).toHaveCount(1);
    await expect(zones.first()).toContainText(["-2.5 ct", "00:00 – 06:00"].join(""));

    // round-trip persistence
    await save.click();
    await expectModalHidden(modal);
    await expect(tariffGrid).toBeVisible();

    await restart();
    await page.reload();

    await tariffGrid.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Advanced" }).click();
    await expect(modal.getByLabel("Charge")).toHaveValue("20");
    await expect(zones).toHaveCount(1);
    await expect(zones.first()).toContainText(["-2.5 ct", "00:00 – 06:00"].join(""));
  });

  test("remove zone above the edited zone", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    const modal = page.getByTestId("tariff-modal");
    await page.getByRole("button", { name: "Add tariff" }).click();
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Add grid import tariff" }).click();

    const zones = modal.getByTestId("property-zone");
    const weekdays = modal.getByRole("button", { name: "Weekdays" });
    const price = modal.getByLabel("Price", { exact: true });
    const saveZone = modal.getByRole("button", { name: "Save", exact: true });

    // form of the preselected provider is loaded
    await expect(price).toBeVisible();
    await modal.getByLabel("Provider").selectOption("Time-based Tariff");

    for (const [value, day] of [
      ["10", "Monday"],
      ["11", "Tuesday"],
      ["12", "Thursday"],
    ] as const) {
      await modal.getByRole("button", { name: "Add zone" }).click();
      await price.fill(value);
      await weekdays.click();
      await modal.getByRole("checkbox", { name: day }).check();
      await weekdays.click();
      await saveZone.click();
    }
    await expect(zones).toHaveCount(3);

    // edit second zone, remove first
    await zones.nth(1).getByRole("button", { name: "edit" }).click();
    await expect(price).toHaveValue("11");
    await zones.nth(0).getByRole("button", { name: "Remove zone" }).click();
    await expect(zones).toHaveCount(2);

    // still editing the same zone
    await expect(price).toHaveValue("11");
    await weekdays.click();
    await modal.getByRole("checkbox", { name: "Wednesday" }).check();
    await weekdays.click();
    await saveZone.click();
    await expect(zones.nth(0)).toContainText("11.0 ct");
    await expect(zones.nth(0)).toContainText("Tue, Wed");
    await expect(zones.nth(1)).toContainText("12.0 ct");
    await expect(zones.nth(1)).toContainText("Thu");
  });
});
