import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalVisible } from "./utils";

test.use({ baseURL: baseUrl() });

test.afterEach(async () => {
  await stop();
});

const CONFIG = "basics.evcc.yaml";
const FLAGS = ["--disable-auth", "--disable-onboarding"];

test.describe("disabled services", () => {
  test("cards", async ({ page }) => {
    await start(CONFIG, null, [...FLAGS, "--disable-ocpp", "--disable-semp"]);
    await page.goto("/#/config");

    await expect(page.getByTestId("ocpp")).toContainText("disabled");
    await expect(page.getByTestId("ocpp").getByRole("button", { name: "edit" })).toBeHidden();
    await expect(page.getByTestId("shm")).toContainText("disabled");
    await expect(page.getByTestId("shm").getByRole("button", { name: "edit" })).toBeHidden();
    await expect(page.getByTestId("eebus").getByRole("button", { name: "edit" })).toBeVisible();
  });

  test("charger templates", async ({ page }) => {
    await start(CONFIG, null, [...FLAGS, "--disable-ocpp", "--disable-eebus"]);
    await page.goto("/#/config");

    await page.getByRole("button", { name: "Add charging point or heater" }).click();
    const lpModal = page.getByTestId("loadpoint-modal");
    await expectModalVisible(lpModal);
    await lpModal.getByRole("button", { name: "Charging point" }).click();
    await lpModal.getByLabel("Title").fill("Garage");
    await lpModal.getByRole("button", { name: "Add charger" }).click();

    const modal = page.getByTestId("charger-modal");
    await expectModalVisible(modal);

    await modal.getByLabel("Manufacturer").selectOption("OCPP 1.6J compatible");
    await expect(modal.getByRole("alert")).toContainText("The OCPP server is disabled");
    await expect(modal.getByRole("alert")).toContainText("--disable-ocpp");
    await expect(modal.getByRole("button", { name: "Validate & save" })).toBeHidden();

    await modal.getByLabel("Manufacturer").selectOption("EEBUS compatible");
    await expect(modal.getByRole("alert")).toContainText("EEBUS is disabled");
    await expect(modal.getByRole("alert")).toContainText("--disable-eebus");
    await expect(modal.getByRole("button", { name: "Validate & save" })).toBeHidden();

    await modal.getByLabel("Manufacturer").selectOption("Demo charger");
    await expect(modal.getByRole("button", { name: "Validate & save" })).toBeVisible();
  });
});
