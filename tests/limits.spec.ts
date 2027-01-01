import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import {
  startSimulator,
  stopSimulator,
  simulatorUrl,
  simulatorConfig,
  simulatorApply,
} from "./simulator";

test.use({ baseURL: baseUrl() });

test.beforeAll(async () => {
  await startSimulator();
});
test.afterAll(async () => {
  await stopSimulator();
});

test.beforeEach(async ({ page }) => {
  await start(simulatorConfig());

  await page.goto(simulatorUrl());
  await page.getByLabel("Grid Power").fill("500");
  await page.getByTestId("vehicle0").getByLabel("SoC").fill("20");
  await page.getByTestId("loadpoint0").getByText("B (connected)").click();
  await simulatorApply(page);
});

test.afterEach(async () => {
  await stop();
});

test.describe("limitSoc", async () => {
  test("survives a reload", async ({ page }) => {
    await page.goto("/");

    await expect(page.getByTestId("limit-soc-value")).toHaveText("100%");
    await page.getByTestId("limit-soc").getByRole("combobox").selectOption("50%");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("50%");

    await page.reload();

    await expect(page.getByTestId("limit-soc-value")).toHaveText("50%");
  });

  test("starts at 5% and includes api-set values", async ({ page, request }) => {
    await page.goto("/");

    const combobox = page.getByTestId("limit-soc").getByRole("combobox");
    await expect(combobox.getByRole("option").first()).toHaveText("5%");

    await request.post("/api/loadpoints/1/limitsoc/42");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("42%");
    await expect(combobox.getByRole("option", { name: "42%" })).toHaveCount(1);
  });

  test("drag back before the server confirms", async ({ page }) => {
    let connected = true;
    await page.routeWebSocket("**/ws", (ws) => {
      const server = ws.connectToServer();
      server.onMessage((message) => {
        if (connected) ws.send(message);
      });
    });
    await page.goto("/");

    const lp = page.getByTestId("loadpoint").first();
    const slider = lp.getByRole("slider");
    const limit = lp.getByTestId("limit-soc").getByRole("combobox");
    await limit.selectOption("80%");
    await expect(slider).toHaveValue("80");
    connected = false;

    const drag = async (from: number, to: number) => {
      const { x, y, width, height } = (await slider.boundingBox())!;
      const saved = page.waitForResponse(`**/api/loadpoints/1/limitsoc/${to}`);
      await page.mouse.move(x + (width * from) / 100, y + height / 2);
      await page.mouse.down();
      await page.mouse.move(x + (width * to) / 100, y + height / 2, { steps: 5 });
      await page.mouse.up();
      await saved;
    };
    await drag(80, 60);
    await expect(limit).toHaveValue("60");
    await drag(60, 80);
    await expect(limit).toHaveValue("80");

    connected = true;
    await page.reload();
    await expect(limit).toHaveValue("80");
  });

  test("can be set even if vehicle isn't connected yet", async ({ page }) => {
    await page.goto(simulatorUrl());
    await page.getByTestId("loadpoint0").getByText("A (disconnected)").click();
    await simulatorApply(page);

    await page.goto("/");
    await expect(page.getByTestId("vehicle-title")).toContainText("blauer e-Golf");
    await expect(page.getByTestId("vehicle-status")).toHaveText("Disconnected.");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("100%");
    await page.getByTestId("limit-soc").getByRole("combobox").selectOption("50%");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("50%");

    await page.goto(simulatorUrl());
    await page.getByTestId("loadpoint0").getByText("B (connected)").click();
    await simulatorApply(page);

    await page.goto("/");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("50%");
  });

  test("limit soc should be resetted when vehicle gets disconnected", async ({ page }) => {
    await page.goto("/");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("100%");
    await page.getByTestId("limit-soc").getByRole("combobox").selectOption("50%");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("50%");

    // disconnect
    await page.goto(simulatorUrl());
    await page.getByTestId("loadpoint0").getByText("A (disconnected)").click();
    await simulatorApply(page);

    await page.goto("/");
    await expect(page.getByTestId("vehicle-title")).toContainText("blauer e-Golf");
    await expect(page.getByTestId("vehicle-status")).toHaveText("Disconnected.");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("100%");

    // connect
    await page.goto(simulatorUrl());
    await page.getByTestId("loadpoint0").getByText("B (connected)").click();
    await simulatorApply(page);

    await page.goto("/");
    await expect(page.getByTestId("vehicle-status")).toHaveText("Connected.");
    await expect(page.getByTestId("limit-soc-value")).toHaveText("100%");
  });
});

test.describe("limitEnergy", async () => {
  test("survives a reload", async ({ page }) => {
    await page.goto("/");

    await expect(page.getByTestId("vehicle-status")).toHaveText("Connected.");

    await page.getByTestId("change-vehicle").locator("select").selectOption("grüner Honda e");

    await expect(page.getByTestId("limit-energy-value")).toHaveText("none");
    await page.getByTestId("limit-energy").getByRole("combobox").selectOption("10 kWh (+35%)");
    await expect(page.getByTestId("limit-energy-value")).toHaveText("10 kWh");

    await page.reload();
    await expect(page.getByTestId("limit-energy-value")).toHaveText("10 kWh");
  });
  test("should not be reset on vehicle change", async ({ page }) => {
    await page.goto("/");

    await page.getByTestId("change-vehicle").locator("select").selectOption("grüner Honda e");
    await page.getByTestId("limit-energy").getByRole("combobox").selectOption("10 kWh (+35%)");

    await page.getByTestId("change-vehicle").locator("select").selectOption("Guest vehicle");
    await expect(page.getByTestId("limit-energy-value")).toHaveText("10 kWh");
  });
});
