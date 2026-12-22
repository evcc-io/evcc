import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalVisible } from "./utils";

test.use({ baseURL: baseUrl() });

test.afterEach(async () => {
  await stop();
});

const CONFIG = "basics.evcc.yaml";
const FLAGS = ["--disable-auth", "--disable-onboarding"];
const SERVICES = [
  { id: "ocpp", flag: "--disable-ocpp" },
  { id: "shm", flag: "--disable-semp" },
  { id: "eebus", flag: "--disable-eebus" },
];

test.describe("disabled services", () => {
  test("cards are editable by default", async ({ page }) => {
    await start(CONFIG);
    await page.goto("/#/config");

    for (const { id } of SERVICES) {
      const card = page.getByTestId(id);
      await expect(card.getByRole("button", { name: "edit" })).toBeVisible();
      await expect(card.getByTestId("device-disabled")).toHaveCount(0);
    }
  });

  test("cards show disabled state", async ({ page }) => {
    await start(CONFIG, null, [...FLAGS, ...SERVICES.map((s) => s.flag)]);
    await page.goto("/#/config");

    for (const { id, flag } of SERVICES) {
      const card = page.getByTestId(id);
      await expect(card.getByTestId("device-disabled")).toContainText("disabled");
      await expect(card.getByTestId("device-disabled")).toContainText(flag);
      await expect(card.getByRole("button")).toHaveCount(0);
    }
  });

  test("only the disabled service is affected", async ({ page }) => {
    await start(CONFIG, null, [...FLAGS, "--disable-ocpp"]);
    await page.goto("/#/config");

    await expect(page.getByTestId("ocpp").getByTestId("device-disabled")).toBeVisible();
    await expect(page.getByTestId("eebus").getByRole("button", { name: "edit" })).toBeVisible();
    await expect(page.getByTestId("shm").getByRole("button", { name: "edit" })).toBeVisible();
  });

  test("charger dialog explains disabled ocpp", async ({ page }) => {
    const errors: Error[] = [];
    page.on("pageerror", (e) => errors.push(e));

    await start(CONFIG, null, [...FLAGS, "--disable-ocpp"]);
    await page.goto("/#/config");
    await page.getByRole("button", { name: "Add charging point or heater" }).click();
    const lpModal = page.getByTestId("loadpoint-modal");
    await expectModalVisible(lpModal);
    await lpModal.getByRole("button", { name: "Charging point" }).click();
    await lpModal.getByLabel("Title").fill("OCPP Test Charger");
    await lpModal.getByRole("button", { name: "Add charger" }).click();

    const modal = page.getByTestId("charger-modal");
    await expectModalVisible(modal);
    await modal.getByLabel("Manufacturer").selectOption("OCPP 1.6J compatible");
    await expect(modal.getByTestId("ocpp-disabled")).toContainText("--disable-ocpp");
    await expect(modal).not.toContainText("Waiting for connection");
    await expect(modal.getByLabel("OCPP-Server URL")).toHaveCount(0);
    expect(errors).toEqual([]);
  });
});
