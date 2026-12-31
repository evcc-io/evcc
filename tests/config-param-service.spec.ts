import { test, expect } from "@playwright/test";
import type { Page } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalVisible, expectDatalistOptions } from "./utils";

test.use({ baseURL: baseUrl() });

const templateFlags = [
  "--disable-auth",
  "--disable-onboarding",
  "--template-type",
  "meter",
  "--template",
  "tests/config-param-service-demo.tpl.yaml",
];

test.beforeAll(async () => {
  await start(undefined, undefined, templateFlags);
});

test.afterAll(async () => {
  await stop();
});

async function openMeterModal(page: Page) {
  await page.goto("/#/config");
  await page.getByRole("button", { name: "Add grid meter" }).click();
  const meterModal = page.getByTestId("meter-modal");
  await expectModalVisible(meterModal);
  await meterModal.getByLabel("Manufacturer").selectOption("Service Demo Meter");
  return meterModal;
}

test.describe("config param service", async () => {
  test("autocomplete simple", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    await expect(meterModal.getByLabel("Important value")).toHaveValue("demo-value");

    const otherValue = meterModal.getByLabel("Other value");
    await expectDatalistOptions(otherValue, ["demo-value"]);

    const country = meterModal.getByLabel("Country");
    await expectDatalistOptions(country, ["germany", "france", "spain"]);
  });

  test("fallback device value", async ({ page }) => {
    const meterModal = await openMeterModal(page);

    await expect(meterModal.getByText("Device value: demo-value (used if empty)")).toBeVisible();
    await expect(meterModal.getByLabel("Device rating")).toHaveValue("");
    await expect(meterModal.getByLabel("Invalid rating")).toHaveValue("");
    await expect(meterModal.getByText("Device value: -1")).toHaveCount(0);
  });

  test("autocomplete dependent", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    await expect(meterModal.getByLabel("Important value")).toHaveValue("demo-value");

    const country = meterModal.getByLabel("Country");
    const city = meterModal.getByLabel("City");

    // initially empty
    await expectDatalistOptions(city, []);

    await country.fill("germany");
    await expectDatalistOptions(city, ["berlin", "munich", "hamburg"]);

    await country.fill("");
    await expectDatalistOptions(city, []);

    await country.fill("france");
    await expectDatalistOptions(city, ["paris", "lyon", "marseille"]);

    await country.fill("fantasy");
    await expectDatalistOptions(city, []);
  });

  test("late response of previous input is ignored", async ({ page }) => {
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    const germanCities = "**/api/config/service/demo/germany/city";
    await page.route(germanCities, async (route) => {
      await held;
      await route.continue();
    });

    const meterModal = await openMeterModal(page);
    const country = meterModal.getByLabel("Country");
    const city = meterModal.getByLabel("City");

    const request = page.waitForRequest(germanCities);
    await country.fill("germany");
    await request;
    await country.fill("france");
    await expectDatalistOptions(city, ["paris", "lyon", "marseille"]);

    const response = page.waitForResponse(germanCities);
    release();
    await (await response).finished();
    await city.click();
    await expectDatalistOptions(city, ["paris", "lyon", "marseille"]);
  });

  test("optional placeholders", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const credentials = meterModal.getByLabel("Credentials");

    // empty optional params are sent as empty strings
    await expect(credentials).toHaveValue("user=");

    await credentials.fill("");
    await meterModal.getByLabel("Username").fill("admin");
    await expect(credentials).toHaveValue("user=admin");
  });

  test("auto-apply single service value", async ({ page }) => {
    const meterModal = await openMeterModal(page);

    // only required single-value field is auto-populated
    await expect(meterModal.getByLabel("Important value")).toHaveValue("demo-value");
    await expect(meterModal.getByLabel("Other value")).toHaveValue("");
    await expect(meterModal.getByLabel("Country")).toHaveValue("");
    await expect(meterModal.getByLabel("City")).toHaveValue("");
  });

  test("clear button", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const valueField = meterModal.getByLabel("Important value");
    await expect(valueField).toHaveValue("demo-value");

    const clearButton = valueField.locator("..").getByLabel("Clear");
    await expect(clearButton).toBeVisible();

    // click clear button and verify it disappears and field is cleared
    await clearButton.click();
    await expect(clearButton).not.toBeVisible();
    await expect(valueField).toHaveValue("");

    // stays empty after service values are updated
    await meterModal.getByLabel("Country").fill("germany");
    await expectDatalistOptions(meterModal.getByLabel("City"), ["berlin", "munich", "hamburg"]);
    await expect(valueField).toHaveValue("");
  });

  test("cleared typed value stays empty", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const credentials = meterModal.getByLabel("Credentials");
    await expect(credentials).toHaveValue("user=");

    await credentials.fill("custom");
    await meterModal.getByLabel("Username").fill("admin");
    await expectDatalistOptions(credentials, ["user=admin"]);

    await credentials.clear();
    await meterModal.getByLabel("Country").fill("germany");
    // service values are updated
    await expectDatalistOptions(meterModal.getByLabel("City"), ["berlin", "munich", "hamburg"]);
    await expect(credentials).toHaveValue("");
  });

  test("cleared value entered before first read stays empty", async ({ page }) => {
    const echo = "**/api/config/service/demo/echo*";
    await page.route(echo, (route) => route.fulfill({ status: 500 }));
    const meterModal = await openMeterModal(page);
    const credentials = meterModal.getByLabel("Credentials");
    await expect(meterModal.getByLabel("Important value")).toHaveValue("demo-value");

    await credentials.fill("custom");
    await page.unroute(echo);
    await meterModal.getByLabel("Username").fill("admin");
    await expectDatalistOptions(credentials, ["user=admin"]);

    await credentials.clear();
    await meterModal.getByLabel("Country").fill("germany");
    // service values are updated
    await expectDatalistOptions(meterModal.getByLabel("City"), ["berlin", "munich", "hamburg"]);
    await expect(credentials).toHaveValue("");
  });

  test("failed read keeps value", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const valueField = meterModal.getByLabel("Important value");
    const credentials = meterModal.getByLabel("Credentials");
    await expect(valueField).toHaveValue("demo-value");
    await expect(credentials).toHaveValue("user=");

    await page.route("**/api/config/service/demo/single", (route) =>
      route.fulfill({ status: 500 })
    );
    await meterModal.getByLabel("Username").fill("admin");
    // service values are updated
    await expect(credentials).toHaveValue("user=admin");
    await expect(valueField).toHaveValue("demo-value");
  });

  test("failed read during validation keeps value", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const credentials = meterModal.getByLabel("Credentials");
    await expect(meterModal.getByLabel("Important value")).toHaveValue("demo-value");
    await expect(credentials).toHaveValue("user=");

    await page.route("**/api/config/service/demo/single", (route) =>
      route.fulfill({ status: 500 })
    );
    await page.route("**/api/config/test/meter*", async (route) => {
      // validation ends after service values are updated
      await expect(credentials).toHaveValue("user=admin");
      await route.fulfill({ json: {} });
    });
    await page.route("**/api/config/devices/meter*", (route) =>
      route.request().method() === "POST"
        ? route.fulfill({ status: 400, json: {} })
        : route.continue()
    );
    const create = page.waitForRequest(
      (req) => req.url().includes("/api/config/devices/meter") && req.method() === "POST"
    );
    await meterModal.getByLabel("Username").fill("admin");
    await meterModal.getByRole("button", { name: "Validate & save" }).click();
    expect((await create).postDataJSON().value).toBe("demo-value");
  });
});

test.describe("config param combobox", async () => {
  test("groups and order", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const address = meterModal.getByRole("combobox", { name: "Device address" });
    await address.click();

    const list = meterModal.getByRole("listbox", { name: "Suggestions" });
    const matching = list.getByRole("group", { name: "Matching" });
    const other = list.getByRole("group", { name: "Other" });

    // used entries last
    await expect(matching.getByRole("option")).toContainText(["192.0.2.30", "192.0.2.10"]);
    await expect(other.getByRole("option")).toContainText([
      "192.0.2.20",
      "192.0.2.50",
      "192.0.2.40",
    ]);

    const used = list.getByRole("option", { name: "192.0.2.10" });
    await expect(used).toContainText("alpha");
    await expect(used).toContainText("Vendor A");
    await expect(used).toContainText("already used");
  });

  test("select by keyboard", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const address = meterModal.getByRole("combobox", { name: "Device address" });
    await address.focus();
    await address.press("ArrowDown");
    await address.press("ArrowDown");
    await address.press("Enter");
    await expect(address).toHaveValue("192.0.2.10");
    await expect(address).toHaveAttribute("aria-expanded", "false");
  });

  test("filter and free text", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const address = meterModal.getByRole("combobox", { name: "Device address" });
    await address.fill("vendor b");
    await expect(meterModal.getByRole("option")).toContainText(["192.0.2.20"]);

    await address.fill("my-device.local");
    await expect(address).toHaveAttribute("aria-expanded", "false");
    await expect(address).toHaveValue("my-device.local");
  });

  test("escape keeps modal open", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    const address = meterModal.getByRole("combobox", { name: "Device address" });
    await address.click();
    await expect(address).toHaveAttribute("aria-expanded", "true");
    await address.press("Escape");
    await expect(address).toHaveAttribute("aria-expanded", "false");
    await expectModalVisible(meterModal);
  });

  test("auto-apply single unused match", async ({ page }) => {
    const meterModal = await openMeterModal(page);
    await expect(meterModal.getByRole("combobox", { name: "Required address" })).toHaveValue(
      "192.0.2.30"
    );
    await expect(meterModal.getByRole("combobox", { name: "Device address" })).toHaveValue("");
  });
});
