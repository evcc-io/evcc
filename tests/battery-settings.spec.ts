import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

test.beforeEach(async () => {
  await start("battery-settings.evcc.yaml");
});
test.afterEach(async () => {
  await stop();
});

test.describe("battery settings", async () => {
  test("battery view", async ({ page }) => {
    await page.goto("/#/battery");

    await expect(page.getByTestId("header")).toContainText("Home Battery");
    await expect(page.getByRole("heading", { name: "Battery usage" })).toContainText("Charge 50%");
    await expect(page.getByRole("heading", { name: "Grid charging" })).toBeVisible();
    await expect(page.getByTestId("battery-status-card")).toContainText("10.0 kWh");
  });

  test("battery usage", async ({ page }) => {
    await page.goto("/#/battery");

    const prioritySoc = page.getByTestId("battery-priority").getByRole("combobox");
    const buffer = page.getByTestId("battery-buffer");
    const bufferSoc = buffer.getByRole("combobox").first();

    await prioritySoc.selectOption("50");
    await expect(prioritySoc).toHaveValue("50");

    await bufferSoc.selectOption("80");
    await expect(bufferSoc).toHaveValue("80");

    const bufferStart = buffer.getByRole("combobox").last();
    await bufferStart.selectOption("90");
    await expect(bufferStart).toHaveValue("90");

    // persisted
    await page.reload();
    await expect(prioritySoc).toHaveValue("50");
    await expect(bufferSoc).toHaveValue("80");
    await expect(bufferStart).toHaveValue("90");
  });

  test("priority above buffer raises buffer and start", async ({ page }) => {
    for (const path of ["prioritysoc/50", "buffersoc/50", "bufferstartsoc/60"]) {
      await expect(await page.request.post(`/api/${path}`)).toBeOK();
    }
    await page.route("**/api/bufferstartsoc/80", async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 500));
      await route.continue();
    });
    await page.goto("/#/battery");

    const prioritySoc = page.getByTestId("battery-priority").getByRole("combobox");
    const buffer = page.getByTestId("battery-buffer").getByRole("combobox");
    await expect(prioritySoc).toHaveValue("50");
    await expect(buffer.first()).toHaveValue("50");
    await expect(buffer.last()).toHaveValue("60");

    const saved = page.waitForResponse("**/api/buffersoc/80");
    await prioritySoc.selectOption("80");
    expect((await saved).status()).toBe(200);

    // persisted
    await page.reload();
    await expect(buffer.first()).toHaveValue("80");
    await expect(buffer.last()).toHaveValue("80");
  });

  test("buffer 100% disables battery-supported charging", async ({ page }) => {
    await page.goto("/#/battery");

    const buffer = page.getByTestId("battery-buffer");
    const bufferSoc = buffer.getByRole("combobox").first();

    await expect(bufferSoc).toHaveValue("100");
    await expect(buffer).toContainText("not used for the charging points");
    await expect(buffer.getByRole("combobox")).toHaveCount(1);

    await bufferSoc.selectOption("80");
    await expect(buffer).toContainText("Start solar charging automatically");
    await expect(buffer.getByRole("combobox")).toHaveCount(2);

    await bufferSoc.selectOption("100");
    await expect(buffer).toContainText("not used for the charging points");
  });

  test("last priority wins over slow earlier request", async ({ page }) => {
    for (const path of ["prioritysoc/50", "buffersoc/50"]) {
      await expect(await page.request.post(`/api/${path}`)).toBeOK();
    }
    await page.route("**/api/buffersoc/80", async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 1000));
      await route.continue();
    });
    await page.goto("/#/battery");

    const prioritySoc = page.getByTestId("battery-priority").getByRole("combobox");
    const bufferSoc = page.getByTestId("battery-buffer").getByRole("combobox").first();
    await expect(prioritySoc).toHaveValue("50");
    await expect(bufferSoc).toHaveValue("50");

    const saved = Promise.all([
      page.waitForResponse("**/api/buffersoc/80"),
      page.waitForResponse("**/api/prioritysoc/70"),
    ]);
    await prioritySoc.selectOption("80");
    await prioritySoc.selectOption("70");
    await saved;

    // persisted
    await page.reload();
    await expect(prioritySoc).toHaveValue("70");
    await expect(bufferSoc).toHaveValue("80");
  });

  test("last buffer wins while the start value is raised", async ({ page }) => {
    for (const path of ["prioritysoc/50", "buffersoc/50", "bufferstartsoc/60"]) {
      await expect(await page.request.post(`/api/${path}`)).toBeOK();
    }
    await page.route(/\/api\/buffer(start)?soc\//, async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 300));
      await route.continue();
    });
    await page.goto("/#/battery");

    const buffer = page.getByTestId("battery-buffer").getByRole("combobox");
    await expect(buffer.first()).toHaveValue("50");
    await expect(buffer.last()).toHaveValue("60");

    const saved = Promise.all([
      page.waitForResponse("**/api/buffersoc/80"),
      page.waitForResponse("**/api/buffersoc/70"),
    ]);
    await buffer.first().selectOption("80");
    await buffer.first().selectOption("70");
    for (const response of await saved) expect(response.status()).toBe(200);

    // persisted
    await page.reload();
    await expect(buffer.first()).toHaveValue("70");
    await expect(buffer.last()).toHaveValue("80");
  });

  test("returns to the saved values after a failed change", async ({ page }) => {
    for (const path of ["prioritysoc/50", "buffersoc/50", "bufferstartsoc/60"]) {
      await expect(await page.request.post(`/api/${path}`)).toBeOK();
    }
    await page.route("**/api/bufferstartsoc/80", (route) => route.fulfill({ status: 500 }));
    await page.goto("/#/battery");

    const prioritySoc = page.getByTestId("battery-priority").getByRole("combobox");
    const buffer = page.getByTestId("battery-buffer").getByRole("combobox");
    await expect(buffer.first()).toHaveValue("50");
    await expect(buffer.last()).toHaveValue("60");

    // buffer is rejected without the higher start value
    const rejected = page.waitForResponse("**/api/buffersoc/80");
    await prioritySoc.selectOption("80");
    expect((await rejected).status()).toBe(400);
    await expect(buffer.first()).toHaveValue("50");
    await expect(buffer.last()).toHaveValue("60");

    // later changes build on the saved values
    const saved = page.waitForResponse("**/api/buffersoc/60");
    await prioritySoc.selectOption("60");
    expect((await saved).status()).toBe(200);
  });

  test("grid charging", async ({ page }) => {
    await page.goto("/#/battery");

    await page.getByLabel("Enable limit").check();
    await page.getByLabel("Price limit").selectOption({ label: "≤ 50.0 ct/kWh" });
    await expect(page.getByTestId("active-hours")).toHaveText(["Active time", "96 hr"].join(""));
    await expect(page.locator("body")).toContainText("5.0 – 50.0 ct");

    await page.getByRole("link", { name: "Charge" }).click();
    await page.getByTestId("energyflow").click();
    await page.getByRole("button", { name: "Grid charging: active (≤ 50.0 ct)" }).click();
    await expect(page).toHaveURL(/#\/battery/);

    // a slot sets its exact price as limit. 10 o'clock is base price with 12h and 24h labels
    const limit = page.getByLabel("Price limit");
    await page.getByTestId("tariff-slot").filter({ hasText: "10" }).first().click();
    await expect(page.getByTestId("active-hours")).toContainText("72 hr");
    await page.reload();
    await expect(limit).toHaveValue("0.20123");
    await expect(limit.getByRole("option", { name: "≤ 20.123 ct/kWh" })).toHaveCount(1);

    await page.getByLabel("Price limit").selectOption({ label: "≤ -10.0 ct/kWh" });
    await expect(page.getByTestId("active-hours")).toHaveText("Active time");

    await page.getByRole("link", { name: "Charge" }).click();
    await expect(
      page.getByRole("button", { name: "Grid charging: when ≤ -10.0 ct" })
    ).toBeVisible();
  });

  test("optimizer automatic mode", async ({ page }) => {
    await page.goto("/#/battery");

    const enableLimit = page.getByRole("switch", { name: "Enable limit" });
    const priceLimit = page.getByRole("combobox", { name: "Price limit" });
    const dischargeControl = page.getByRole("switch", { name: /Prevent home battery discharge/ });
    const optimizerHints = page.getByText(
      "Disabled by automatic control. The optimizer decides instead.",
      {
        exact: true,
      }
    );

    await expect(enableLimit).toBeEnabled();
    await expect(priceLimit).toBeEnabled();
    await expect(dischargeControl).toBeEnabled();
    await expect(optimizerHints).toHaveCount(0);

    await expect(await page.request.post("/api/config/optimizerautomatic/full")).toBeOK();

    await expect(enableLimit).toBeDisabled();
    await expect(priceLimit).toBeDisabled();
    await expect(dischargeControl).toBeDisabled();
    await expect(optimizerHints).toHaveCount(2);
    await expect(optimizerHints.first()).toBeVisible();
    await expect(optimizerHints.last()).toBeVisible();
    await expect(page.getByTestId("battery-priority").getByRole("combobox")).toBeEnabled();
    await expect(page.getByTestId("battery-buffer").getByRole("combobox").first()).toBeEnabled();

    // battery only level takes over the battery settings as well
    await expect(await page.request.post("/api/config/optimizerautomatic/battery")).toBeOK();
    await expect(enableLimit).toBeDisabled();
    await expect(dischargeControl).toBeDisabled();
    await expect(optimizerHints).toHaveCount(2);

    await expect(await page.request.post("/api/config/optimizerautomatic/off")).toBeOK();

    await expect(enableLimit).toBeEnabled();
    await expect(priceLimit).toBeEnabled();
    await expect(dischargeControl).toBeEnabled();
    await expect(optimizerHints).toHaveCount(0);

    // disabling the optimizer releases automatic mode
    await expect(await page.request.post("/api/config/optimizerautomatic/full")).toBeOK();
    await expect(enableLimit).toBeDisabled();
    await expect(await page.request.post("/api/config/optimizer/false")).toBeOK();
    await expect(enableLimit).toBeEnabled();
    await expect(optimizerHints).toHaveCount(0);
  });

  test("holddischarge mode display", async ({ page }) => {
    await page.goto("/");
    await page.getByTestId("energyflow").click();

    const discharge = page.getByTestId("energyflow-entry-batterydischarge");
    const charge = page.getByTestId("energyflow-entry-batterycharge");

    await expect(discharge).toContainText("Battery discharging");
    await expect(charge).toContainText("Battery charging");

    // enable discharge lock
    await page.goto("/#/battery");
    await page
      .getByLabel("Prevent home battery discharge in fast mode and during planned charging.")
      .check();
    await page.waitForLoadState("networkidle");
    await page.getByRole("link", { name: "Charge" }).click();

    await page.getByTestId("energyflow").click();
    await expect(discharge).toContainText("Battery (discharge locked)");
    await expect(charge).toContainText("Battery charging");
  });
});
