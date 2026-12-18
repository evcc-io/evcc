import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { enableExperimental, expectModalVisible, openMoreMenu } from "./utils";

const CONFIG = "basics.evcc.yaml";
const SQL = "optimize.sql";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

test.afterEach(async () => {
  await stop();
});

test.describe("optimize page", async () => {
  test.beforeEach(async () => {
    await start(CONFIG, SQL);
  });

  test("menu entry visible without optimizer result", async ({ page }) => {
    await page.goto("/");
    await openMoreMenu(page);
    await page.getByRole("link", { name: "Optimize" }).click();
    await expect(page.getByRole("heading", { name: "Optimize Debug" })).toBeVisible();
  });

  test("empty state while collecting data", async ({ page }) => {
    await page.goto("/#/optimize");
    await expect(page.getByTestId("optimize-empty")).toContainText("collecting data");
    await expect(page.getByText("Net grid cost")).not.toBeVisible();
    await page.getByRole("link", { name: "Check logs" }).click();
    await expect(page.getByTestId("log-search")).toHaveValue("optimizer");
  });

  test("disabled state", async ({ page }) => {
    await page.goto("/#/optimize");
    await expect(page.getByTestId("optimize-empty")).toBeVisible();

    await expect(await page.request.post("/api/config/optimizer/false")).toBeOK();
    await expect(page.getByText("The optimizer is disabled.")).toBeVisible();

    // settings open in place, the page stays reachable without its menu entry
    await page.getByRole("button", { name: "Open settings" }).click();
    const modal = page.getByTestId("optimizer-modal");
    await expectModalVisible(modal);
    await expect(modal.getByTestId("sponsor-token-required")).toBeVisible();
    await expect(modal.getByRole("switch", { name: "Enable Optimizer" })).toBeDisabled();
    await expect(page).toHaveURL("/#/optimize");
  });
});

test.describe("self-hosted optimizer", async () => {
  test.beforeEach(async () => {
    await start(CONFIG, undefined, undefined, { OPTIMIZER_URI: "http://optimizer.invalid" });
  });

  test("enables without sponsor token", async ({ page }) => {
    await page.goto("/#/config");
    await enableExperimental(page);

    await page.getByTestId("optimizer").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("optimizer-modal");
    await expectModalVisible(modal);
    await expect(modal.getByTestId("sponsor-token-required")).not.toBeVisible();
    await expect(modal).not.toContainText("evcc optimization service");

    const enableSwitch = modal.getByRole("switch", { name: "Enable Optimizer" });
    await expect(enableSwitch).toBeEnabled();
    await enableSwitch.check();

    const automaticSwitch = modal.getByRole("switch", { name: "Automatic control" });
    await expect(automaticSwitch).toBeEnabled();
    await automaticSwitch.check();
    await expect(modal.getByLabel("Controls")).toBeEnabled();
  });
});
