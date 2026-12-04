import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalVisible, openMoreMenu } from "./utils";
import { ChildProcess } from "child_process";

test.use({ baseURL: baseUrl() });

let instance: ChildProcess | undefined;

test.beforeAll(async () => {
  instance = await start(undefined, undefined, ["--demo"]);
});
test.afterAll(async () => {
  // force quit by instance, shutdown endpoint disabled
  await stop(instance);
});

test.beforeEach(async ({ page }) => {
  await page.goto("/");
});

test.describe("demo mode", async () => {
  test("no admin password prompt", async ({ page }) => {
    await expect(page.getByTestId("onboarding-modal")).toHaveCount(0);
  });

  test("site title", async ({ page }) => {
    await expect(page.getByRole("heading", { name: "Demo Mode" })).toBeVisible();
  });

  test("three loadpoints", async ({ page }) => {
    await expect(page.getByTestId("loadpoint")).toHaveCount(3);
    await expect(page.getByTestId("loadpoint").nth(0)).toContainText("Carport");
    await expect(page.getByTestId("loadpoint").nth(1)).toContainText("Garage");
    await expect(page.getByTestId("loadpoint").nth(2)).toContainText("Heat pump");
  });

  test("pv systems and consumers", async ({ page }) => {
    await page.getByTestId("energyflow").click();

    await page.getByTestId("energyflow-entry-production").click();
    await expect(page.getByTestId("energyflow-entry-production-0")).toContainText("South roof");
    await expect(page.getByTestId("energyflow-entry-production-1")).toContainText("Garage roof");
    await expect(page.getByTestId("energyflow-entry-production-2")).toContainText("Balcony");

    await page.getByTestId("energyflow-entry-home").click();
    await expect(page.getByTestId("energyflow-entry-consumer")).toContainText([
      "Dishwasher",
      "Dryer",
      "E-bike",
      "Fridge",
      "Washing machine",
    ]);
  });

  test("auth is locked", async ({ page }) => {
    await openMoreMenu(page);
    await page.getByRole("link", { name: "Configuration" }).click();
    const loginModal = page.getByTestId("login-modal");
    await expectModalVisible(loginModal);
    await expect(loginModal).toContainText("Login is not supported in demo mode.");
  });
});
