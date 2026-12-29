import { test, expect } from "@playwright/test";
import { start, stop, restart, baseUrl, SERVER_TZ } from "./evcc";
import { expectModalVisible, expectModalHidden } from "./utils";

test.use({ baseURL: baseUrl() });

const CONFIG = "plan.evcc.yaml";
// neither the server zone nor the browser zone of the test run
const ZONE = "America/New_York";

test.beforeEach(async () => {
  await start(CONFIG);
});

test.afterEach(async () => {
  await stop();
});

// "Mon" and "09:30" of an instant in the time zone
const inZone = (date: Date, timeZone: string) => ({
  weekday: date.toLocaleDateString("en-US", { weekday: "short", timeZone }),
  time: date.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", timeZone }),
});

test.describe("time zone", () => {
  test("set in site settings", async ({ page }) => {
    await page.goto("/#/config");

    // not set yet, and the browser shows another time than the server
    const site = page.getByTestId("generalconfig-site");
    const notice = site.getByTitle("Time zone not set");
    await expect(notice).toBeVisible();
    const badge = page.getByTestId("tab-more").getByTestId("tab-badge");
    await expect(badge).toBeVisible();

    await site.getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("site-modal");
    await expectModalVisible(modal);

    const field = modal.getByLabel("Time zone");
    await expect(field).toHaveValue("");
    const hint = modal.getByText("Select the time zone of your site and save.");
    await expect(hint).toBeVisible();
    await expect(field).toHaveAttribute("placeholder", `System time zone (${SERVER_TZ})`);

    // unknown names are not saved
    await field.fill("Mars/Olympus");
    await modal.getByRole("button", { name: "Save" }).click();
    await expect(modal.getByText("Unknown time zone.")).toBeVisible();

    await field.fill("new york");
    await modal.getByRole("option", { name: ZONE }).click();
    await expect(field).toHaveValue(ZONE);
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);

    // saved, the running time zone stays until restart
    await expect(notice).toHaveCount(0);
    await expect(badge).toHaveCount(0);
    await expect(page.getByTestId("restart-needed")).toBeVisible();
    expect((await (await page.request.get("/api/state")).json()).timezone).toBe(SERVER_TZ);

    await restart(CONFIG);
    await page.goto("/#/config");
    await expect(site).toContainText("Plan");
    await expect(notice).toHaveCount(0);
    expect((await (await page.request.get("/api/state")).json()).timezone).toBe(ZONE);

    await site.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await expect(field).toHaveValue(ZONE);
  });

  test("charging plan in the time zone", async ({ page }) => {
    await page.request.put("/api/config/timezone", { data: JSON.stringify(ZONE) });
    await restart(CONFIG);

    await page.goto("/");
    const lp = page.getByTestId("loadpoint").first();
    await lp
      .getByTestId("change-vehicle")
      .getByRole("combobox")
      .selectOption("Vehicle with SoC with Capacity");
    await expect(lp.getByTestId("vehicle-name")).toHaveText("Vehicle with SoC with Capacity");

    await lp.getByRole("button", { name: "Smart", exact: true }).click();
    await lp.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    await page.getByTestId("static-plan-day").selectOption({ index: 1 });
    await page.getByTestId("static-plan-time").fill("09:30");
    await page.getByTestId("static-plan-soc").selectOption("80%");
    await page.getByTestId("static-plan-active").click();
    await page.getByRole("button", { name: "Close", exact: true }).click();

    const button = lp.getByTestId("charging-plan").getByRole("button");
    await expect(button).toContainText("09:30");

    // stored as 09:30 in the time zone, whatever time the browser and the server process show
    const state = await (await page.request.get("/api/state")).json();
    const plan = inZone(new Date(state.loadpoints[0].effectivePlanTime), ZONE);
    expect(plan.time).toBe("09:30");
    await expect(button).toContainText(`${plan.weekday} 09:30`);

    // the form shows the same time again
    await lp.getByTestId("charging-plan").getByRole("button").click();
    await expect(page.getByTestId("static-plan-time")).toHaveValue("09:30");
  });
});
