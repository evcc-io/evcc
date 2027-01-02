import { test, expect, devices, type Page, type Locator } from "@playwright/test";
import { start, stop, baseUrl, SERVER_TZ } from "./evcc";
import {
  expectModalVisible,
  expectModalHidden,
  enableAppContext,
  expectAppEvent,
  openMoreMenu,
} from "./utils";

test.use({ baseURL: baseUrl() });

const mobile = devices["iPhone 12 Mini"].viewport;
const desktop = devices["Desktop Chrome"].viewport;

test.beforeAll(async () => {
  await start("sessions.evcc.yaml", "sessions.sql");
});
test.afterAll(async () => {
  await stop();
});

async function selectLoadpointFilter(page: Page, value: string) {
  await page
    .getByTestId("filter-loadpoint")
    .locator("visible=true")
    .getByRole("combobox")
    .selectOption(value);
}

async function selectVehicleFilter(page: Page, value: string) {
  await page
    .getByTestId("filter-vehicle")
    .locator("visible=true")
    .getByRole("combobox")
    .selectOption(value);
}

test.describe("basics", async () => {
  test("navigation to sessions", async ({ page }) => {
    await page.goto("/");
    await page.getByRole("link", { name: "Sessions" }).click();
    await expect(page.getByRole("heading", { name: "Charging Sessions" })).toBeVisible();
  });
  test("month without data", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=6");
    await expect(page.getByTestId("sessions-nodata")).toHaveCount(1);
    await expect(page.getByTestId("sessions-entry")).toHaveCount(0);
  });
  test("month with data", async ({ page }) => {
    await page.setViewportSize(desktop);
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("navigate-month")).toHaveText("May");
    await expect(page.getByTestId("navigate-year")).toHaveText("2023");
    await expect(page.getByTestId("sessions-nodata")).toHaveCount(0);
    await expect(page.getByRole("table")).toBeVisible();
    await expect(page.getByTestId("sessions-head")).toHaveCount(1);
    await expect(page.getByTestId("sessions-head").locator("th")).toHaveCount(11);

    await expect(page.getByTestId("sessions-head-energy")).toContainText("ChargedkWh");
    await expect(page.getByTestId("sessions-foot-energy")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-energy")).toHaveText("20.0");

    await expect(page.getByTestId("sessions-head-addedRange")).toContainText("Rangekm");
    await expect(page.getByTestId("sessions-foot-addedRange")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-addedRange")).toHaveText("+80");

    await expect(page.getByTestId("sessions-head-solar")).toContainText("Solar%");
    await expect(page.getByTestId("sessions-foot-solar")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-solar")).toHaveText("67.3");

    await expect(page.getByTestId("sessions-head-price")).toContainText("Cost€");
    await expect(page.getByTestId("sessions-foot-price")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-price")).toHaveText("5.50");

    await expect(page.getByTestId("sessions-head-avgPrice")).toContainText("⌀ Pricect/kWh");
    await expect(page.getByTestId("sessions-foot-avgPrice")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-avgPrice")).toHaveText("27.5");

    await expect(page.getByTestId("sessions-head-chargeDuration")).toContainText("Durationh:mm");
    await expect(page.getByTestId("sessions-foot-chargeDuration")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-chargeDuration")).toHaveText("1:30");

    await expect(page.getByTestId("sessions-head-avgPower")).toContainText("⌀ PowerkW");
    await expect(page.getByTestId("sessions-foot-avgPower")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-avgPower")).toHaveText("10.0");

    await expect(page.getByTestId("sessions-entry")).toHaveCount(4);
  });
});

test.describe("mobile basics", async () => {
  test("column select", async ({ page }) => {
    await page.setViewportSize(mobile);
    await page.goto("/#/sessions?year=2023&month=5");

    await expect(page.getByTestId("sessions-head").locator("th")).toHaveCount(5);

    await expect(page.getByTestId("sessions-head-energy")).toContainText("ChargedkWh");
    await expect(page.getByTestId("sessions-foot-energy")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-energy")).toHaveText("20.0");

    await page.getByTestId("sessions-head-energy").getByRole("combobox").selectOption("Solar");
    await expect(page.getByTestId("sessions-head-solar")).toContainText("Solar%");
    await expect(page.getByTestId("sessions-foot-solar")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-solar")).toHaveText("67.3");

    await page.getByTestId("sessions-head-solar").getByRole("combobox").selectOption("Cost");
    await expect(page.getByTestId("sessions-head-price")).toContainText("Cost€");
    await expect(page.getByTestId("sessions-foot-price")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-price")).toHaveText("5.50");

    await page.getByTestId("sessions-head-price").getByRole("combobox").selectOption("⌀ Price");
    await expect(page.getByTestId("sessions-head-avgPrice")).toContainText("⌀ Pricect/kWh");
    await expect(page.getByTestId("sessions-foot-avgPrice")).toBeVisible();
    await expect(page.getByTestId("sessions-foot-avgPrice")).toHaveText("27.5");
  });

  test("keep selection when paging", async ({ page }) => {
    await page.setViewportSize(mobile);
    await page.goto("/#/sessions?year=2023&month=5");

    await page.getByTestId("sessions-head-energy").getByRole("combobox").selectOption("Solar");
    await page.getByTestId("navigate-next-year-month").click();
    await page.getByTestId("navigate-prev-year-month").click();
    await expect(page.getByTestId("sessions-head-solar")).toContainText("Solar%");
  });
});

test.describe("paging", async () => {
  test("prev/next links", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("navigate-next-month")).not.toBeDisabled();
    await expect(page.getByTestId("navigate-prev-month")).not.toBeDisabled();
  });
  test("next month", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await page.getByTestId("navigate-next-month").click();
    await expect(page.getByTestId("navigate-month")).toHaveText("June");
    await expect(page.getByTestId("navigate-year")).toHaveText("2023");
    await expect(page.getByTestId("navigate-next-month")).not.toBeDisabled();
    await expect(page.getByTestId("navigate-prev-month")).not.toBeDisabled();
  });
  test("prev month", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=6");
    await page.getByTestId("navigate-prev-month").click();
    await expect(page.getByTestId("navigate-month")).toHaveText("May");
    await expect(page.getByTestId("navigate-year")).toHaveText("2023");
  });
});

for (const [name, viewport] of Object.entries({ desktop, mobile })) {
  test.describe(`filter on ${name}`, async () => {
    test("by vehicle", async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto("/#/sessions?year=2023&month=5");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(4);

      await selectVehicleFilter(page, "blauer e-Golf (2)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(2);
      await expect(page.getByTestId("sessions-entry").nth(0)).toHaveText(/blauer e-Golf/);
      await expect(page.getByTestId("sessions-entry").nth(1)).toHaveText(/blauer e-Golf/);

      await selectVehicleFilter(page, "weißes Model 3 (2)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(2);
      await expect(page.getByTestId("sessions-entry").nth(0)).toHaveText(/weißes Model 3/);
      await expect(page.getByTestId("sessions-entry").nth(1)).toHaveText(/weißes Model 3/);

      await selectVehicleFilter(page, "all vehicles (4)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(4);
    });

    test("by loadpoint", async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto("/#/sessions?year=2023&month=5");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(4);

      await selectLoadpointFilter(page, "Carport (3)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(3);
      await expect(page.getByTestId("sessions-entry").nth(0)).toHaveText(/Carport/);
      await expect(page.getByTestId("sessions-entry").nth(1)).toHaveText(/Carport/);
      await expect(page.getByTestId("sessions-entry").nth(2)).toHaveText(/Carport/);

      await selectLoadpointFilter(page, "Garage (1)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(1);
      await expect(page.getByTestId("sessions-entry").nth(0)).toHaveText(/Garage/);

      await selectLoadpointFilter(page, "all charging points (4)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(4);
    });

    test("by vehicle and loadpoint", async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto("/#/sessions?year=2023&month=5");

      await selectLoadpointFilter(page, "Carport (3)");
      await selectVehicleFilter(page, "weißes Model 3 (1)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(1);
      await expect(page.getByTestId("sessions-entry")).toHaveText(/Carport/);
      await expect(page.getByTestId("sessions-entry")).toHaveText(/weißes Model 3/);

      await selectVehicleFilter(page, "blauer e-Golf (2)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(2);
      await expect(page.getByTestId("sessions-entry").nth(0)).toHaveText(/Carport/);
      await expect(page.getByTestId("sessions-entry").nth(0)).toHaveText(/blauer e-Golf/);
      await expect(page.getByTestId("sessions-entry").nth(1)).toHaveText(/Carport/);
      await expect(page.getByTestId("sessions-entry").nth(1)).toHaveText(/blauer e-Golf/);
    });

    test("by vehicle and loadpoint disabled options", async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto("/#/sessions?year=2023&month=5");

      await selectVehicleFilter(page, "blauer e-Golf (2)");
      const option = page
        .getByTestId("filter-loadpoint")
        .locator("visible=true")
        .locator("option[value=Garage]");
      await expect(option).toHaveAttribute("disabled", "");
      await expect(option).toHaveText("Garage (0)");
    });

    test("keep filter when paging", async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto("/#/sessions?year=2023&month=5");

      await selectLoadpointFilter(page, "Carport (3)");
      await expect(page.getByTestId("sessions-entry")).toHaveCount(3);
      if (name === "mobile") {
        await page.getByTestId("navigate-next-year-month").click();
        await page.getByTestId("navigate-prev-year-month").click();
      } else {
        await page.getByTestId("navigate-next-month").click();
        await page.getByTestId("navigate-prev-month").click();
      }
      await expect(page.getByTestId("sessions-entry")).toHaveCount(3);
    });
  });
}

test.describe("columns desktop", async () => {
  test("show vehicle column if multiple different exist", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("vehicle")).toBeVisible();
  });
  test("show loadpoint column if multiple different exist", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("loadpoint")).toBeVisible();
  });
  test("show co2 column it has values", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=3");
    await expect(page.getByTestId("sessions-head-co2")).toBeVisible();
  });
  test("select odometer column if it has values", async ({ page }) => {
    await page.setViewportSize({ width: 800, height: 800 });
    await page.goto("/#/sessions?year=2023&month=3");
    await expect(
      page.getByTestId("sessions-head-price").locator("option[value=odometer]")
    ).toHaveCount(1);
    await page.getByTestId("sessions-head-price").getByRole("combobox").selectOption("odometer");
    await expect(page.getByTestId("sessions-head-odometer")).toBeVisible();
    await expect(page.getByTestId("sessions-entry").nth(0)).toContainText("12,345");
    await expect(page.getByTestId("sessions-foot-odometer")).toHaveText("");
  });
  test("hide co2 column if it doesnt have values", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("sessions-head-co2")).toHaveCount(0);
  });
  test("hide odometer column if it doesnt have values", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("sessions-head-odometer")).toHaveCount(0);
  });
});

// current month as the ui shows it, in the time zone of the server
const now = new Intl.DateTimeFormat("en-US", {
  timeZone: SERVER_TZ,
  year: "numeric",
  month: "numeric",
}).formatToParts(new Date());
const nowPart = (type: string) => Number(now.find((p) => p.type === type)?.value);
const YEAR = nowPart("year");
const MONTH = nowPart("month");

const openDownloadMenu = async (page: Page) => {
  const toggle = page.getByRole("button", { name: "Download" });
  if ((await toggle.getAttribute("aria-expanded")) !== "true") {
    await toggle.click();
  }
};

test.describe("csv export", async () => {
  test("total export", async ({ page }) => {
    await page.goto("/#/sessions?period=total");
    await openDownloadMenu(page);
    await expect(page.getByRole("link", { name: "CSV" })).toHaveAttribute(
      "href",
      "./api/sessions?lang=en&format=csv"
    );
    await expect(page.getByRole("link", { name: "XLSX" })).toHaveAttribute(
      "href",
      "./api/sessions?lang=en&format=xlsx"
    );
    await expect(page.getByRole("link", { name: "JSON" })).toHaveAttribute(
      "href",
      "./api/sessions?lang=en&format=json"
    );
  });
  test("year export", async ({ page }) => {
    // fixed year
    await page.goto("/#/sessions?period=year&year=2023");
    await openDownloadMenu(page);
    await expect(page.getByRole("link", { name: "CSV" })).toHaveAttribute(
      "href",
      "./api/sessions?lang=en&year=2023&format=csv"
    );

    // current year
    await page.goto(`/#/sessions?period=year`);
    await openDownloadMenu(page);
    await expect(page.getByRole("link", { name: "CSV" })).toHaveAttribute(
      "href",
      `./api/sessions?lang=en&year=${YEAR}&format=csv`
    );
  });
  test("monthly export", async ({ page }) => {
    await page.goto("/#/sessions?&year=2023&month=5");
    await openDownloadMenu(page);
    await expect(page.getByRole("link", { name: "CSV" })).toHaveAttribute(
      "href",
      "./api/sessions?lang=en&year=2023&month=5&format=csv"
    );

    // current month
    await page.goto(`/#/sessions`);
    await openDownloadMenu(page);
    await expect(page.getByRole("link", { name: "CSV" })).toHaveAttribute(
      "href",
      `./api/sessions?lang=en&year=${YEAR}&month=${MONTH}&format=csv`
    );
  });
});

test.describe("csv export download", async () => {
  test("in browser context", async ({ page }) => {
    await page.goto("/#/sessions?period=total");
    const downloadPromise = page.waitForEvent("download");
    await openDownloadMenu(page);
    await page.getByRole("link", { name: "CSV" }).click();
    const download = await downloadPromise;
    expect(download.url()).toContain("format=csv");
    expect(download.suggestedFilename()).toBe("session.csv");
  });

  test("xlsx via default button", async ({ page }) => {
    await page.goto("/#/sessions?period=total");
    const downloadPromise = page.waitForEvent("download");
    await page.getByRole("link", { name: "Download" }).click();
    const download = await downloadPromise;
    expect(download.url()).toContain("format=xlsx");
    expect(download.suggestedFilename()).toBe("session.xlsx");
  });

  test("json with attachment header", async ({ page }) => {
    await page.goto("/#/sessions?period=total");
    const downloadPromise = page.waitForEvent("download");
    await openDownloadMenu(page);
    await page.getByRole("link", { name: "JSON" }).click();
    const download = await downloadPromise;
    expect(download.url()).toContain("format=json");
    expect(download.suggestedFilename()).toBe("session.json");
  });

  test("in app context", async ({ page }) => {
    await enableAppContext(page);
    await page.goto("/#/sessions?period=total");
    await openDownloadMenu(page);
    await page.getByRole("link", { name: "CSV" }).click();
    expect(await expectAppEvent(page)).toMatchObject({
      type: "download",
      url: expect.stringContaining("/api/sessions?lang=en&format=csv"),
    });
  });
});

test.describe("session details", async () => {
  test("show session details (session 5)", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await page.getByTestId("sessions-entry").nth(0).click();
    const modal = page.getByTestId("session-details");
    await expectModalVisible(modal);

    await expect(modal.getByRole("heading", { name: "Charging Session" })).toBeVisible();
    await expect(modal.getByLabel("Charging point")).toHaveValue("Garage");
    await expect(modal.getByLabel("Vehicle")).toHaveValue("weißes Model 3");
    await expect(modal.getByTestId("session-details-date")).toContainText(
      ["Thu, May 4, 2023, 22:00", "Fri, May 5, 2023, 06:00"].join("")
    );
    await expect(modal.getByTestId("session-details-energy")).toContainText("5.0 kWh");
    await expect(modal.getByTestId("session-details-energy")).toContainText("1:00");
    await expect(modal.getByTestId("session-details-autarky")).toContainText("0.0% (0.0 kWh)");
    await expect(modal.getByTestId("session-details-pv")).toHaveCount(0);
    await expect(modal.getByTestId("session-details-battery")).toHaveCount(0);
    await expect(modal.getByTestId("session-details-price")).toContainText("2.50 € 50.0 ct/kWh");
    await expect(modal.getByTestId("session-details-co2")).toHaveCount(0);
    await expect(modal.getByTestId("session-details-added-range")).toContainText("+25 km");
    await expect(modal.getByTestId("session-details-odometer")).toContainText("Add value");
    await expect(modal.getByTestId("session-details-meter")).toHaveCount(0);
    await expect(modal.getByTestId("session-details-delete")).toContainText("Delete");
  });

  test("show session details with CO2 data (session 1)", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=3");
    await page.getByTestId("sessions-entry").nth(0).click();
    const modal = page.getByTestId("session-details");
    await expectModalVisible(modal);

    await expect(modal.getByLabel("Charging point")).toHaveValue("Carport");
    await expect(modal.getByLabel("Vehicle")).toHaveValue("blauer e-Golf");
    await expect(modal.getByTestId("session-details-date")).toContainText(
      ["Wed, Mar 1, 2023, 07:00", "Tue, May 2, 2023, 12:00"].join("")
    );
    await expect(modal.getByTestId("session-details-energy")).toContainText("10.0 kWh");
    await expect(modal.getByTestId("session-details-energy")).toContainText("1:00");
    await expect(modal.getByTestId("session-details-autarky")).toContainText("100.0% (10.0 kWh)");
    await expect(modal.getByTestId("session-details-pv")).toContainText("60.0% (6.0 kWh)");
    await expect(modal.getByTestId("session-details-battery")).toContainText("40.0% (4.0 kWh)");
    await expect(modal.getByTestId("session-details-price")).toContainText("2.00 € 20.0 ct/kWh");
    await expect(modal.getByTestId("session-details-co2")).toContainText("3 kg");
    await expect(modal.getByTestId("session-details-co2")).toContainText("300 g/kWh");
    await expect(modal.getByTestId("session-details-added-range")).toContainText("+60 km");
    await expect(modal.getByTestId("session-details-odometer")).toContainText("12,345 km");
  });

  test("date format setting (session 1)", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=3");
    const modal = page.getByTestId("session-details");
    const date = modal.getByTestId("session-details-date");

    // auto format
    await page.getByTestId("sessions-entry").nth(0).click();
    await expectModalVisible(modal);
    await expect(date).toContainText("Wed, Mar 1, 2023, 07:00");
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    await openMoreMenu(page);
    await page.getByRole("button", { name: "User Interface", exact: true }).click();
    const settings = page.getByTestId("global-settings-modal");
    await expectModalVisible(settings);
    await settings.getByLabel("Date format").selectOption("ymd");
    await settings.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(settings);

    await page.getByTestId("sessions-entry").nth(0).click();
    await expectModalVisible(modal);
    await expect(date).toContainText("Wed 2023-03-01 07:00");
  });

  test("edit session (session 5)", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await page.getByTestId("sessions-entry").nth(0).click();
    const modal = page.getByTestId("session-details");
    const entry = page.getByTestId("sessions-entry").nth(0);
    await expectModalVisible(modal);

    // select guest vehicle
    await modal.getByLabel("Vehicle").selectOption("Guest vehicle");
    await expect(entry).not.toContainText("Model 3");
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    await page.reload();
    await page.getByTestId("sessions-entry").nth(0).click();
    await expectModalVisible(modal);
    await expect(modal.getByLabel("Vehicle")).toHaveValue("");

    // edit carport and select known vehicle
    await modal.getByLabel("Charging point").selectOption("Carport");
    await expect(entry).toContainText("Carport");
    await modal.getByLabel("Vehicle").selectOption("blauer e-Golf");
    await expect(entry).toContainText("blauer e-Golf");
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    await page.reload();
    await page.getByTestId("sessions-entry").nth(0).click();
    await expectModalVisible(modal);
    await expect(modal.getByLabel("Charging point")).toHaveValue("Carport");
    await expect(modal.getByLabel("Vehicle")).toHaveValue("blauer e-Golf");
  });

  test("delete session (session 5)", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("sessions-entry")).toHaveCount(4);
    await page.getByTestId("sessions-entry").nth(0).click();
    const modal = page.getByTestId("session-details");
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(modal);

    // confirm: cancel
    const confirmModal = page.getByTestId("session-details-confirm");
    await expectModalVisible(confirmModal);
    await confirmModal.getByRole("button", { name: "Cancel" }).click();
    await expectModalHidden(confirmModal);
    await expectModalVisible(modal);

    // confirm: delete
    await modal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(modal);
    await expectModalVisible(confirmModal);
    await confirmModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(confirmModal);
    await expectModalHidden(modal);

    // item removed
    await expect(page.getByTestId("sessions-entry")).toHaveCount(3);
    await page.reload();
    await expect(page.getByTestId("sessions-entry")).toHaveCount(3);
  });
});

test.describe("edit odometer", async () => {
  async function openFirstSession(page: Page) {
    await page.getByTestId("sessions-entry").nth(0).click();
    await expectModalVisible(page.getByTestId("session-details"));
  }

  async function closeSession(page: Page) {
    const modal = page.getByTestId("session-details");
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);
  }

  async function setDistanceUnit(page: Page, unit: string) {
    await openMoreMenu(page);
    await page.getByRole("button", { name: "User Interface", exact: true }).click();
    const settings = page.getByTestId("global-settings-modal");
    await expectModalVisible(settings);
    await settings.getByRole("radio", { name: `Units: ${unit}` }).click();
    await settings.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(settings);
  }

  test("edit existing value and convert between km and miles (session 1)", async ({ page }) => {
    const odometer = page.getByTestId("session-details").getByLabel("Mileage");

    await page.goto("/#/sessions?year=2023&month=3");
    await openFirstSession(page);
    await expect(odometer).toContainText("12,345 km");
    await odometer.click();
    await expect(odometer).toHaveValue("12345");
    await odometer.fill("100000");
    await odometer.press("Enter");
    // value reloads from the server after save
    await expect(odometer).toContainText("100,000 km");

    // switch to miles, value converts on display (100000 km -> 62137 mi)
    await closeSession(page);
    await setDistanceUnit(page, "miles");
    await openFirstSession(page);
    await expect(odometer).toContainText("62,137 mi");

    // edit in miles
    await odometer.click();
    await expect(odometer).toHaveValue("62137");
    await odometer.fill("50000");
    await odometer.press("Enter");
    await expect(odometer).toContainText("50,000 mi");

    // switch back to km, value round-trips (50000 mi -> ~80,467 km)
    await closeSession(page);
    await setDistanceUnit(page, "km");
    await openFirstSession(page);
    await expect(odometer).toContainText("80,467 km");
  });

  test("add missing value (session 4)", async ({ page }) => {
    const odometer = page.getByTestId("session-details").getByLabel("Mileage");

    await page.goto("/#/sessions?year=2023&month=5");
    await openFirstSession(page);
    await expect(odometer).toContainText("Add value");
    await odometer.click();
    await expect(odometer).toHaveValue("");
    await odometer.fill("1000");
    await odometer.press("Enter");
    await expect(odometer).toContainText("1,000 km");

    // clearing the field deletes the value
    await odometer.click();
    await odometer.fill("");
    await odometer.press("Enter");
    await expect(odometer).toContainText("Add value");
  });
});

// Y-axis labels rendered by echarts: position=right uses text-anchor=start.
// DOM order: axis name first, then ticks bottom→top (min, ..., max).
async function yAxis(c: Locator): Promise<string[]> {
  const els = c.locator('svg text[text-anchor="start"]');
  await els.first().waitFor();
  return els.allTextContents();
}

test.describe("chart axis scale", async () => {
  test("kWh for regular sessions", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=5");
    expect((await yAxis(page.getByTestId("sessions-chart")))[0]).toBe("kWh");
  });

  test("sub-1 kWh switches to Wh, floored at 1000", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=7");
    expect(await yAxis(page.getByTestId("sessions-chart"))).toEqual([
      "Wh",
      "0",
      "250",
      "500",
      "750",
      "1,000",
    ]);
  });

  test("sub-1 kg CO2 switches to g, floored at 1000", async ({ page }) => {
    await page.goto("/#/sessions?year=2023&month=7");
    await page.getByRole("button", { name: "CO₂" }).click();
    expect(await yAxis(page.getByTestId("sessions-chart"))).toEqual([
      "g",
      "0",
      "250",
      "500",
      "750",
      "1,000",
    ]);
  });
});
