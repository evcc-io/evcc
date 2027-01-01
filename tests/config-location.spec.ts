import { test, expect, type Page } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import { expectModalVisible, expectModalHidden } from "./utils";

test.use({ baseURL: baseUrl() });

const CONFIG = "basics.evcc.yaml";
const COORDINATES = "52.5156, 13.3801";

const PLACES = {
  features: [
    {
      geometry: { type: "Point", coordinates: [13.38007, 52.51557] },
      properties: {
        street: "Unter den Linden",
        housenumber: "77",
        postcode: "10117",
        city: "Berlin",
        country: "Germany",
        countrycode: "DE",
      },
    },
    {
      geometry: { type: "Point", coordinates: [8.6731, 52.1152] },
      properties: {
        street: "Unter den Linden",
        housenumber: "77",
        postcode: "32052",
        city: "Herford",
        country: "Germany",
        countrycode: "DE",
      },
    },
  ],
};

// 1x1 px
const TILE = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==",
  "base64"
);

const VIENNA = {
  geometry: { type: "Point", coordinates: [16.3695, 48.2089] },
  properties: { street: "Graben", city: "Wien", country: "Austria", countrycode: "AT" },
};
const LISBON = {
  geometry: { type: "Point", coordinates: [-9.1393, 38.7139] },
  properties: { street: "Rossio", city: "Lisboa", country: "Portugal", countrycode: "PT" },
};

// search and map never reach the real services, the requests are collected
async function mockServices(page: Page, places: object = PLACES) {
  const requests: string[] = [];
  await page.route("https://photon.komoot.io/**", (route) => {
    requests.push(route.request().url());
    return route.fulfill({ json: places });
  });
  await page.route("https://tile.openstreetmap.org/**", (route) => {
    requests.push(route.request().url());
    return route.fulfill({ contentType: "image/png", body: TILE });
  });
  return requests;
}

async function openSiteModal(page: Page) {
  await page.goto("/#/config");
  await page.getByTestId("generalconfig-site").getByRole("button", { name: "edit" }).click();
  const modal = page.getByTestId("site-modal");
  await expectModalVisible(modal);
  return modal;
}

test.beforeEach(async () => {
  await start(CONFIG);
});

test.afterEach(async () => {
  await stop();
});

test.describe("site location", () => {
  test("coordinates", async ({ page }) => {
    const requests = await mockServices(page);
    let modal = await openSiteModal(page);
    const field = modal.getByLabel("Location");
    await expect(field).toHaveValue("");

    await field.fill("52.51557 13.38007");
    await expect(modal.getByText("Vehicles within 100 m count as at home.")).toBeVisible();
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);

    await restart(CONFIG);
    modal = await openSiteModal(page);
    await expect(modal.getByLabel("Location")).toHaveValue(COORDINATES);
    const map = modal.getByRole("img", { name: "Map" });
    await expect(map).toHaveCount(0);
    expect(requests).toEqual([]);

    await modal.getByRole("button", { name: "Show on map" }).click();
    await expect(map).toBeVisible();
    await expect.poll(() => requests.length).toBeGreaterThan(0);

    // remove
    await modal.getByLabel("Location").fill("");
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);
    modal = await openSiteModal(page);
    await expect(modal.getByLabel("Location")).toHaveValue("");
  });

  test("address search", async ({ page }) => {
    const requests = await mockServices(page);
    let modal = await openSiteModal(page);
    const field = modal.getByLabel("Location");

    await field.pressSequentially("Unter den Linden 77");
    await expect(modal.getByRole("option", { name: "Unter den Linden 77" })).toHaveCount(2);
    await expect(modal.getByText("© OpenStreetMap contributors")).toBeVisible();
    await modal.getByRole("option", { name: "Unter den Linden 77, 10117 Berlin" }).click();
    await expect(field).toHaveValue("Unter den Linden 77, 10117 Berlin");

    // the country follows the address, its time zone is not the one of the browser
    await expect(modal.getByLabel("Country")).toHaveValue("DE");
    await expect(modal.getByLabel("Time zone")).toHaveValue("");

    const location = modal.getByTestId("site-location");
    await expect(location).toContainText(COORDINATES);
    await expect(modal.getByRole("img", { name: "Map" })).toBeVisible();
    expect(requests.some((url) => url.startsWith("https://photon.komoot.io/api/"))).toBe(true);

    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);

    // only the coordinates are kept
    modal = await openSiteModal(page);
    await expect(modal.getByLabel("Location")).toHaveValue(COORDINATES);
  });

  test("unresolved address", async ({ page }) => {
    await mockServices(page);
    const modal = await openSiteModal(page);

    await modal.getByLabel("Location").fill("Unter den Linden");
    await expect(modal.getByRole("option", { name: "Unter den Linden 77" })).toHaveCount(2);
    await modal.getByRole("button", { name: "Save" }).click();
    await expect(modal.getByText("Pick a suggestion or enter coordinates.")).toBeVisible();
    await expectModalVisible(modal);
  });

  test("search failure", async ({ page }) => {
    await page.route("https://photon.komoot.io/**", (route) => route.abort());
    const modal = await openSiteModal(page);

    await modal.getByLabel("Location").fill("Unter den Linden");
    await expect(modal.getByText("Network Error")).toBeVisible();
    await expect(modal.getByRole("option", { name: "Unter den Linden 77" })).toHaveCount(0);
  });

  test("time zone follows the country until chosen", async ({ page }) => {
    await mockServices(page, { features: [VIENNA, LISBON] });
    const modal = await openSiteModal(page);
    const country = modal.getByLabel("Country");
    const timezone = modal.getByLabel("Time zone");
    const pick = async (street: string, city: string) => {
      await modal.getByLabel("Location").fill(street);
      await modal.getByRole("option", { name: `${street}, ${city}` }).click();
    };

    await pick("Graben", "Wien");
    await expect(country).toHaveValue("AT");
    await expect(timezone).toHaveValue("Europe/Vienna");

    // several time zones, none is a safe guess
    await pick("Rossio", "Lisboa");
    await expect(country).toHaveValue("PT");
    await expect(timezone).toHaveValue("");

    await country.selectOption("AT");
    await expect(timezone).toHaveValue("Europe/Vienna");
    await country.selectOption("FR");
    await expect(timezone).toHaveValue("Europe/Paris");

    // chosen by the user
    await timezone.fill("Europe/Madrid");
    await pick("Rossio", "Lisboa");
    await expect(country).toHaveValue("PT");
    await expect(timezone).toHaveValue("Europe/Madrid");
  });

  test.describe("browser in the country", () => {
    test.use({ timezoneId: "Europe/Berlin" });

    test("time zone prefill", async ({ page }) => {
      await mockServices(page);
      const modal = await openSiteModal(page);

      await modal.getByLabel("Country").selectOption("FR");
      await modal.getByLabel("Location").pressSequentially("Unter den Linden 77");
      await modal.getByRole("option", { name: "Unter den Linden 77, 10117 Berlin" }).click();
      await expect(modal.getByLabel("Country")).toHaveValue("DE");
      await expect(modal.getByLabel("Time zone")).toHaveValue("Europe/Berlin");
    });
  });
});
