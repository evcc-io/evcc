import { test, expect, devices, type Page, type Locator } from "@playwright/test";
import { start, stop, baseUrl, restart, SERVER_TZ } from "./evcc";
import { addDemoCharger, expectModalHidden, finishLoadpoint, newLoadpoint } from "./utils";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

const mobile = devices["iPhone 12 Mini"].viewport;

const CONFIG = "plan.evcc.yaml";
const CONFIG_NO_TARIFF = "basics.evcc.yaml";
const CONFIG_FIXED_TARIFF = "plan-fixed-tariff.evcc.yaml";
const CONFIG_CO2 = "battery-settings-co2.evcc.yaml";

test.beforeEach(async () => {
  await start(CONFIG);
});

test.afterEach(async () => {
  await stop();
});

// weekday as the ui shows it, in the time zone of the server
function getWeekday(offset = 1, style: "long" | "short" = "long") {
  // calendar days, a day with a daylight saving change is not 24 hours long
  const today = new Date().toLocaleDateString("en-CA", { timeZone: SERVER_TZ });
  const [year, month, day] = today.split("-").map(Number);
  const date = new Date(Date.UTC(year!, month! - 1, day! + offset, 12));
  return date.toLocaleDateString("en-US", { weekday: style, timeZone: "UTC" });
}

// wait for the websocket update, the plan modal depends on the vehicle's SoC/capacity
async function selectVehicle(lp: Locator, title: string) {
  await lp.getByTestId("change-vehicle").getByRole("combobox").selectOption(title);
  await expect(lp.getByTestId("vehicle-name")).toHaveText(title);
}

async function setAndVerifyPlan(
  page: Page,
  lp: Locator,
  { soc, energy }: { soc?: string; energy?: string }
) {
  await lp.getByTestId("charging-plan-button").click();

  if (soc) {
    await page.getByTestId("static-plan-soc").selectOption(soc);
  }
  if (energy) {
    // select "25 kWh (+50%)" by providing "25 kWh" as option text
    const optionText = await page
      .getByTestId("static-plan-energy")
      .locator("option", { hasText: energy })
      .textContent();
    await page.getByTestId("static-plan-energy").selectOption(optionText);
  }
  await page.getByTestId("static-plan-active").click();
  await page.getByRole("button", { name: "Close" }).click();
  await expect(lp.getByTestId("charging-plan")).toContainText(soc || energy!);
}

async function verifyRepeatingPlanAvailable(page: Page, lp: Locator, expected: boolean) {
  await lp.getByTestId("charging-plan-button").click();
  if (expected) {
    await expect(page.getByTestId("repeating-plan-add")).toBeVisible();
  } else {
    await expect(page.getByTestId("repeating-plan-add")).not.toBeVisible();
  }
  await page.getByRole("button", { name: "Close" }).click();
}

test.describe("basic functionality", async () => {
  test("vehicle with soc and capacity, set and restart", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();

    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await expect(lp1.getByTestId("plan-marker")).not.toBeVisible();
    await expect(lp1.getByText("Loadpoint", { exact: true })).toBeVisible();

    await lp1.getByTestId("limit-soc").getByRole("combobox").selectOption("90%");
    await lp1.getByRole("button", { name: "Smart", exact: true }).click();
    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();

    await page.getByTestId("static-plan-day").selectOption({ index: 1 });
    await page.getByTestId("static-plan-time").fill("09:30");
    await page.getByTestId("static-plan-soc").selectOption("80%");
    await page.getByTestId("plan-strategy").getByRole("button", { name: "cheapest" }).click();
    await expect(page.getByLabel("Late Charging")).toBeVisible();
    await page.getByLabel("Late Charging").selectOption("1 hour");
    await page.getByTestId("static-plan-active").click();
    await page.getByRole("button", { name: "Close", exact: true }).click();

    const tomorrowShort = getWeekday(1, "short");
    await expect(lp1.getByTestId("plan-marker")).toBeVisible();
    await expect(lp1.getByTestId("charging-plan").getByRole("button")).toHaveText(
      [`${tomorrowShort} 09:30`, "80%"].join("")
    );

    await expect(lp1.getByTestId("vehicle-status-charger")).toHaveText("Connected.");
    await expect(lp1.getByTestId("vehicle-status-planstart")).toHaveText(
      new RegExp(`${tomorrowShort} .*`)
    );
    await expect(lp1.getByTestId("plan-marker")).toBeVisible();
    await expect(lp1.getByTestId("charging-plan").getByRole("button")).toHaveText(
      [`${tomorrowShort} 09:30`, "80%"].join("")
    );
    await lp1.getByTestId("charging-plan").getByRole("button").click();
    await expect(page.getByTestId("static-plan-soc")).toHaveValue("80");
  });
});

test.describe("vehicle variations", async () => {
  test.describe("guest vehicle", async () => {
    test("kWh based plan and limit, no repeats", async ({ page }) => {
      await page.goto("/");

      const lp1 = await page.getByTestId("loadpoint").first();

      await expect(lp1.getByTestId("vehicle-name")).toHaveText("Guest vehicle");

      // kWh based limit
      await lp1.getByTestId("limit-energy").getByRole("combobox").selectOption("50 kWh");

      // kWh based plan
      await setAndVerifyPlan(page, lp1, { energy: "25 kWh" });

      // no repeating plans option
      await verifyRepeatingPlanAvailable(page, lp1, false);
    });

    test("non-standard energy values are visible in dropdown", async ({ page }) => {
      await page.goto("/");
      const lp1 = await page.getByTestId("loadpoint").first();

      // verify guest vehicle
      await expect(lp1.getByTestId("vehicle-name")).toHaveText("Guest vehicle");

      // create plan with non-standard energy value via API
      const response = await page.request.post(
        `/api/loadpoints/1/plan/energy/32/2050-09-04T05:00:00.000Z`
      );
      expect(response.status()).toBe(200);

      // verify plan is shown
      const plan = await lp1.getByTestId("charging-plan");
      await expect(plan).toContainText("32 kWh");

      // open modal and verify dropdown
      await plan.getByRole("button").click();
      const modal = await page.getByTestId("charging-plan-modal").first();
      const energySelect = modal.getByTestId("static-plan-energy");
      await expect(energySelect).toBeVisible();

      // verify non-standard value is selected
      await expect(energySelect).toHaveValue("32");
      await energySelect.selectOption("70");
      await expect(energySelect).toHaveValue("70");
    });

    test("plan date beyond the day dropdown range stays selected", async ({ page }) => {
      await page.goto("/");
      const lp1 = await page.getByTestId("loadpoint").first();

      // verify guest vehicle
      await expect(lp1.getByTestId("vehicle-name")).toHaveText("Guest vehicle");

      // plan in 2050, beyond the 7 days the day dropdown offers. Noon UTC is the
      // same calendar day in all time zones the ui could bucket it in.
      const day = "2050-09-04";
      const response = await page.request.post(
        `/api/loadpoints/1/plan/energy/25/${day}T12:00:00.000Z`
      );
      expect(response.status()).toBe(200);

      // verify plan is shown
      const plan = await lp1.getByTestId("charging-plan");
      await expect(plan).toContainText("25 kWh");

      // open modal and verify dropdown
      await plan.getByRole("button").click();
      const modal = await page.getByTestId("charging-plan-modal").first();
      const daySelect = modal.getByTestId("static-plan-day");
      await expect(daySelect).toBeVisible();

      // the out of range day is offered and selected, not silently dropped
      await expect(daySelect).toHaveValue(day);
    });
  });

  test.describe("vehicle no soc no capacity", async () => {
    test("kWh based plan and limit, no repeats", async ({ page }) => {
      await page.goto("/");

      const lp1 = await page.getByTestId("loadpoint").first();

      await selectVehicle(lp1, "Vehicle no SoC no Capacity");

      // kWh based limit
      await lp1.getByTestId("limit-energy").getByRole("combobox").selectOption("50 kWh");

      // kWh based plan
      await setAndVerifyPlan(page, lp1, { energy: "25 kWh" });

      // no repeating plans option
      await verifyRepeatingPlanAvailable(page, lp1, false);
    });
  });

  test.describe("vehicle no soc with capacity", async () => {
    test("kWh based plan and limit, no repeats", async ({ page }) => {
      await page.goto("/");

      const lp1 = await page.getByTestId("loadpoint").first();

      await selectVehicle(lp1, "Vehicle no SoC with Capacity");

      // kWh based limit
      await lp1.getByTestId("limit-energy").getByRole("combobox").selectOption("50 kWh (+50%)");

      // kWh based plan
      await setAndVerifyPlan(page, lp1, { energy: "25 kWh" });

      // no repeating plans option
      await verifyRepeatingPlanAvailable(page, lp1, false);
    });
  });

  test.describe("vehicle with soc no capacity", async () => {
    test("kWh based plan and soc based limit, no repeats", async ({ page }) => {
      await page.goto("/");

      const lp1 = await page.getByTestId("loadpoint").first();

      await selectVehicle(lp1, "Vehicle with SoC no Capacity");

      // soc based limit
      await lp1.getByTestId("limit-soc").getByRole("combobox").selectOption("80%");

      // soc based plan
      await setAndVerifyPlan(page, lp1, { energy: "50 kWh" });

      // no repeating plans option
      await verifyRepeatingPlanAvailable(page, lp1, false);
    });
  });

  test.describe("vehicle with soc with capacity", async () => {
    test("soc based plan and limit, with repeats", async ({ page }) => {
      await page.goto("/");

      const lp1 = await page.getByTestId("loadpoint").first();

      await selectVehicle(lp1, "Vehicle with SoC with Capacity");

      // soc based limit
      await lp1.getByTestId("limit-soc").getByRole("combobox").selectOption("80%");

      // soc based plan
      await setAndVerifyPlan(page, lp1, { soc: "60%" });

      // repeating plans option
      await verifyRepeatingPlanAvailable(page, lp1, true);
    });

    test("non-standard soc values are visible in dropdown", async ({ page }) => {
      await page.goto("/");
      const lp1 = await page.getByTestId("loadpoint").first();
      await selectVehicle(lp1, "Vehicle with SoC with Capacity");

      // create plan with non-standard SoC value via API
      const response = await page.request.post(
        `/api/vehicles/vehicleSocCapacity/plan/soc/72/2050-09-04T05:00:00.000Z`
      );
      expect(response.status()).toBe(200);

      // verify plan is shown
      const plan = await lp1.getByTestId("charging-plan");
      await expect(plan).toContainText("72%");

      // open modal and verify dropdown
      plan.getByRole("button").click();
      const modal = await page.getByTestId("charging-plan-modal").first();
      const socSelect = modal.getByTestId("static-plan-soc");

      // verify non-standard value is selected
      await expect(socSelect).toHaveValue("72");
      await socSelect.selectOption("80%");
      await expect(socSelect).toHaveValue("80");
    });
  });

  test.describe("loadpoint with soc, guest vehicle", async () => {
    test("kWh based plan and soc based limit, no repeats", async ({ page }) => {
      await page.goto("/");

      const lp2 = await page.getByTestId("loadpoint").last();

      // change vehicle
      await expect(lp2.getByTestId("vehicle-name")).toHaveText("Guest vehicle");

      // soc based limit
      await lp2.getByTestId("limit-soc").getByRole("combobox").selectOption("80%");

      // soc based plan
      await setAndVerifyPlan(page, lp2, { energy: "50 kWh" });

      // no repeating plans option
      await verifyRepeatingPlanAvailable(page, lp2, false);
    });
  });

  test.describe("loadpoint with soc, vehicle with capacity", async () => {
    test("soc based plan and limit, with repeats", async ({ page }) => {
      await page.goto("/");

      const lp2 = await page.getByTestId("loadpoint").last();

      await selectVehicle(lp2, "Vehicle no SoC with Capacity");

      // soc based limit
      await lp2.getByTestId("limit-soc").getByRole("combobox").selectOption("80%");

      // soc based plan
      await setAndVerifyPlan(page, lp2, { soc: "60%" });

      // repeating plans option
      await verifyRepeatingPlanAvailable(page, lp2, true);
    });
  });
});

test.describe("preview", async () => {
  const cases = [
    {
      szenario: "kWh based plan",
      vehicle: "Vehicle no SoC with Capacity",
      goalId: "static-plan-energy",
    },
    {
      szenario: "soc based plan",
      vehicle: "Vehicle with SoC with Capacity",
      goalId: "static-plan-soc",
    },
  ];

  cases.forEach((c) => {
    test(c.szenario, async ({ page }) => {
      await page.goto("/");

      const lp1 = await page.getByTestId("loadpoint").first();

      await selectVehicle(lp1, c.vehicle);

      await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();

      // initial set -> preview plan
      await page.getByTestId("static-plan-day").selectOption({ index: 1 });
      await page.getByTestId("static-plan-time").fill("09:30");
      await page.getByTestId(c.goalId).selectOption("80");
      await expect(page.getByTestId("plan-preview-title")).toHaveText("Preview plan");

      // activate -> active plan
      await page.getByTestId("static-plan-active").click();
      await expect(page.getByTestId("plan-preview-title")).toHaveText("Active plan");

      await page.getByTestId(c.goalId).selectOption("90");
      await expect(page.getByTestId("plan-preview-title")).toHaveText("Active plan");

      // apply -> active plan
      await expect(page.getByTestId("static-plan-apply")).toBeVisible();
      await page.getByTestId("static-plan-apply").click();
      await expect(page.getByTestId("static-plan-apply")).not.toBeVisible();
      await expect(page.getByTestId("plan-preview-title")).toHaveText("Active plan");

      await page.getByTestId("static-plan-time").fill("23:30");
      await expect(page.getByTestId("plan-preview-title")).toHaveText("Active plan");
      await expect(page.getByTestId("static-plan-apply")).toBeVisible();

      // deactivate
      await page.getByTestId("static-plan-active").click();
      await expect(page.getByTestId("plan-preview-title")).toHaveText("Preview plan");
    });
  });
  test("fixed tariff: show prices", async ({ page }) => {
    await restart(CONFIG_FIXED_TARIFF);
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();

    const modal = await page.getByTestId("charging-plan-modal");
    await expect(modal.getByTestId("tariff-value")).toHaveText(
      ["Energy price", "40.0 ct/kWh"].join("")
    );
  });
});

test.describe("warnings", async () => {
  test("goal not reachable in time", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();

    await selectVehicle(lp1, "Vehicle with SoC with Massive Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();

    await page.getByTestId("static-plan-active").click();

    // match this text but with fuzzy date "getByText('Goal will be reached 52:10 h')"
    await expect(page.getByTestId("plan-warnings")).toHaveText(/Goal will be reached .* later/);
  });
  test("time in the past", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();

    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();

    await expect(page.getByTestId("plan-entry-warnings")).not.toBeVisible();

    await page.getByTestId("static-plan-day").selectOption({ index: 0 });
    // start of today is never in the future, 00:01 is during the first minute of the day
    await page.getByTestId("static-plan-time").fill("00:00");

    await expect(page.getByTestId("plan-entry-warnings")).toContainText(
      "Pick a time in the future, Marty."
    );
  });
});

test.describe("repeating", async () => {
  test("add and remove plans", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = await page.getByTestId("charging-plan-modal");

    // one static plan, no number
    await expect(modal.getByTestId("plan-entry")).toHaveCount(1);
    await expect(modal.getByTestId("plan-entry").first()).not.toContainText("#1");

    // add plan
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    await expect(modal.getByTestId("plan-entry")).toHaveCount(2);
    await expect(modal.getByTestId("plan-entry").first()).toContainText("#1");
    await expect(modal.getByTestId("plan-entry").last()).toContainText("#2");

    // remove plan
    await modal.getByTestId("plan-entry").last().getByRole("button", { name: "Remove" }).click();
    await expect(modal.getByTestId("plan-entry")).toHaveCount(1);
    await expect(modal.getByTestId("plan-entry").first()).not.toContainText("#1");
  });

  test("remove plan keeps weekdays of the following plan", async ({ page }) => {
    await page.goto("/");

    const lp1 = page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");
    await lp1.getByTestId("charging-plan-button").click();
    const modal = page.getByTestId("charging-plan-modal");
    const plans = modal.getByTestId("plan-entry");
    const days = plans.nth(1).getByTestId("repeating-plan-weekdays");

    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    await expect(plans).toHaveCount(2);
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    await expect(plans).toHaveCount(3);

    // change first repeating plan, then remove it
    await days.getByRole("button").click();
    await days.getByRole("checkbox", { name: "Monday" }).uncheck();
    await expect(days.getByRole("button")).toHaveText("Tue – Fri");
    await days.getByRole("button").click(); // close
    await plans.nth(1).getByRole("button", { name: "Remove" }).click();
    await expect(plans).toHaveCount(2);

    await expect(days.getByRole("button")).toHaveText("Mon – Fri");
    await days.getByRole("button").click();
    await days.getByRole("checkbox", { name: "Friday" }).uncheck();
    await expect(days.getByRole("button")).toHaveText("Mon – Thu");
  });

  test("vehicle change shows weekdays of the new vehicle", async ({ page, context }) => {
    await page.goto("/");

    const lp1 = page.getByTestId("loadpoint").first();
    const modal = page.getByTestId("charging-plan-modal");
    const plans = modal.getByTestId("plan-entry");
    const days = plans.nth(1).getByTestId("repeating-plan-weekdays");

    // other vehicle without monday
    await selectVehicle(lp1, "Vehicle with SoC with Massive Capacity");
    await lp1.getByTestId("charging-plan-button").click();
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    await expect(plans).toHaveCount(2);
    await days.getByRole("button").click();
    await days.getByRole("checkbox", { name: "Monday" }).uncheck();
    await expect(days.getByRole("button")).toHaveText("Tue – Fri");
    await days.getByRole("button").click(); // close
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    await selectVehicle(lp1, "Vehicle with SoC with Capacity");
    await lp1.getByTestId("charging-plan-button").click();
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    await expect(plans).toHaveCount(2);
    await expect(days.getByRole("button")).toHaveText("Mon – Fri");

    // change vehicle in another tab while the dialog is open
    const otherTab = await context.newPage();
    await otherTab.goto("/");
    await selectVehicle(
      otherTab.getByTestId("loadpoint").first(),
      "Vehicle with SoC with Massive Capacity"
    );

    await expect(days.getByRole("button")).toHaveText("Tue – Fri");
    await days.getByRole("button").click();
    await days.getByRole("checkbox", { name: "Friday" }).uncheck();
    await expect(days.getByRole("button")).toHaveText("Tue – Thu");
  });

  test("quick weekday clicks are all saved", async ({ page }) => {
    let received = "";
    page.on("websocket", (ws) => {
      ws.on("framereceived", ({ payload }) => {
        received += payload.toString();
      });
    });
    await page.goto("/");

    const lp1 = page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");
    await lp1.getByTestId("charging-plan-button").click();
    const modal = page.getByTestId("charging-plan-modal");
    const plans = modal.getByTestId("plan-entry");
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    await expect(plans).toHaveCount(2);

    // hold back saves
    const saves: (() => void)[] = [];
    await page.route("**/plan/repeating", async (route) => {
      await new Promise<void>((resolve) => saves.push(resolve));
      await route.continue();
    });

    const days = plans.nth(1).getByTestId("repeating-plan-weekdays");
    await days.getByRole("button").click();
    await days.getByRole("checkbox", { name: "Monday" }).click();
    await days.getByRole("checkbox", { name: "Tuesday" }).click();
    await expect.poll(() => saves.length).toBe(1);

    // state without monday only arrives after the click on tuesday
    saves[0]!();
    await expect.poll(() => received.includes('"weekdays":[2,3,4,5]')).toBe(true);
    await days.getByRole("checkbox", { name: "Wednesday" }).click();

    await expect.poll(() => saves.length).toBe(2);
    saves[1]!();
    await expect.poll(() => saves.length).toBe(3);
    saves[2]!();
    await expect.poll(() => received.includes('"weekdays":[4,5]')).toBe(true);
  });

  test("preview static and repeating plan", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = await page.getByTestId("charging-plan-modal");

    // one static plan
    await expect(modal.getByTestId("plan-entry")).toHaveCount(1);

    await modal.getByTestId("static-plan-day").selectOption({ index: 1 }); // tomorrow
    await modal.getByTestId("static-plan-time").fill("09:00");

    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Preview plan");
    await expect(modal.getByTestId("target-text")).toContainText("09:00");

    // add repeating plan
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    await modal.getByTestId("repeating-plan-weekdays").click();
    await modal.getByRole("checkbox", { name: "Select all" }).check();
    await modal.getByTestId("repeating-plan-time").fill("11:11");

    // with multiple plans, preview shows first plan
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Preview plan: #1");
    await expect(modal.getByTestId("target-text")).toContainText("09:00");

    // activate #1 - should show next plan #1
    await modal.getByTestId("static-plan-active").click();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #1");
    await expect(modal.getByTestId("target-text")).toContainText("09:00");

    // deactivate #1, activate #2 - should show next plan #2
    await modal.getByTestId("static-plan-active").click();
    await modal.getByTestId("repeating-plan-active").click();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #2");
    await expect(modal.getByTestId("target-text")).toContainText("11:11");

    // back to preview if no active plan
    await modal.getByTestId("repeating-plan-active").click();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Preview plan: #1");
    await expect(modal.getByTestId("target-text")).toContainText("9:00");
  });

  test("weekday selection", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = await page.getByTestId("charging-plan-modal");

    await modal.getByRole("button", { name: "Add repeating plan" }).click();

    // weekday select should have value "Mo-Fr"
    await expect(modal.getByTestId("repeating-plan-weekdays").getByRole("button")).toHaveText(
      "Mon – Fri"
    );

    // select all weekdays
    await modal.getByTestId("repeating-plan-weekdays").click();
    await modal.getByRole("checkbox", { name: "Select all" }).click();
    await expect(modal.getByTestId("repeating-plan-weekdays").getByRole("button")).toHaveText(
      "Mon – Sun"
    );

    // select none
    await modal.getByRole("checkbox", { name: "Select all" }).click();
    await expect(modal.getByTestId("repeating-plan-weekdays").getByRole("button")).toHaveText("–");

    // select specific weekdays
    await modal.getByRole("checkbox", { name: "Thursday" }).check();
    await expect(modal.getByTestId("repeating-plan-weekdays").getByRole("button")).toHaveText(
      "Thu"
    );
    await modal.getByTestId("repeating-plan-weekdays").click(); // close

    // activate
    await modal.getByTestId("repeating-plan-time").fill("09:22");
    await modal.getByTestId("repeating-plan-active").click();

    // specific weekday and time
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #2");
    await expect(modal.getByTestId("target-text")).toContainText("Thu 09:22");
  });

  test("next plan", async ({ page }) => {
    await page.goto("/");

    const yesterday = getWeekday(-1);
    const tomorrow = getWeekday(1);

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = await page.getByTestId("charging-plan-modal");

    // configure static plan for tomorrow
    const plan1 = modal.getByTestId("plan-entry").nth(0);
    await plan1.getByTestId("static-plan-day").selectOption({ index: 1 });
    await plan1.getByTestId("static-plan-time").fill("09:30");
    await plan1.getByTestId("static-plan-soc").selectOption("80%");
    await plan1.getByTestId("static-plan-active").click();

    // add repeating plan for tomorrow
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan2 = modal.getByTestId("plan-entry").nth(1);
    const days2 = plan2.getByTestId("repeating-plan-weekdays");
    await days2.click();
    await days2.getByRole("checkbox", { name: "Select all" }).click();
    await days2.getByRole("checkbox", { name: "Select all" }).click();
    await days2.getByRole("checkbox", { name: tomorrow }).check();
    await days2.click(); // close
    await plan2.getByTestId("repeating-plan-time").fill("09:20");
    await plan2.getByTestId("repeating-plan-active").click();

    // add repeating plan for every day
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan3 = modal.getByTestId("plan-entry").nth(2);
    const days3 = plan3.getByTestId("repeating-plan-weekdays");
    await days3.click();
    await days3.getByRole("checkbox", { name: "Select all" }).check();
    await days3.click(); // close
    await plan3.getByTestId("repeating-plan-time").fill("09:10");
    await plan3.getByTestId("repeating-plan-active").click();

    // check next plans
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #3");
    await expect(modal.getByTestId("target-text")).toContainText("9:10");

    // disable plan #3
    await plan3.getByTestId("repeating-plan-active").click();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #2");
    await expect(modal.getByTestId("target-text")).toContainText("9:20");

    // change plan #2 to yesterday
    await days2.click();
    await days2.getByRole("checkbox", { name: tomorrow }).click(); // uncheck
    await days2.getByRole("checkbox", { name: yesterday }).click(); // check
    await days2.click(); // close
    // no changes yet
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #2");
    await expect(modal.getByTestId("target-text")).toContainText("9:20");

    // apply
    await plan2.getByTestId("repeating-plan-apply").click();
    await expect(plan2.getByTestId("repeating-plan-apply")).not.toBeVisible();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #1");
    await expect(modal.getByTestId("target-text")).toContainText("9:30");

    // set lower targets than vehicle soc (50%)
    await plan1.getByTestId("static-plan-soc").selectOption("40%");
    await plan1.getByTestId("static-plan-apply").click();
    await expect(plan1.getByTestId("static-plan-apply")).not.toBeVisible();
    await plan2.getByTestId("repeating-plan-soc").selectOption("40%");
    await plan2.getByTestId("repeating-plan-apply").click();
    await expect(plan2.getByTestId("repeating-plan-apply")).not.toBeVisible();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Goal already reached");
  });

  test("repeating plan persistence", async ({ page }) => {
    await page.goto("/");

    const tomorrow = getWeekday(1);
    const tomorrowShort = getWeekday(1, "short");

    let lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = await page.getByTestId("charging-plan-modal").first();

    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan = modal.getByTestId("plan-entry").nth(1);
    await plan.getByTestId("repeating-plan-weekdays").click();
    await plan.getByRole("checkbox", { name: "Select all" }).click(); // check all
    await plan.getByRole("checkbox", { name: "Select all" }).click(); // uncheck all
    await plan.getByRole("checkbox", { name: tomorrow }).check();
    await plan.getByTestId("repeating-plan-time").fill("09:20");
    await plan.getByTestId("repeating-plan-weekdays").click(); // close dropdown
    await modal.getByTestId("plan-strategy").getByRole("button", { name: "cheapest" }).click();
    await expect(modal.getByLabel("Late Charging")).toBeVisible();
    await modal.getByLabel("Late Charging").selectOption("2 hours");
    await plan.getByTestId("repeating-plan-active").click();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #2");
    await expect(modal.getByTestId("target-text")).toContainText("09:20");
    await modal.getByRole("button", { name: "Close", exact: true }).click();
    await expect(
      lp1.getByTestId("charging-plan").getByRole("button", { name: `${tomorrowShort} 09:20` })
    ).toBeVisible();

    await restart(CONFIG);
    await page.goto("/");

    lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1
      .getByTestId("charging-plan")
      .getByRole("button", { name: `${tomorrowShort} 09:20` })
      .click();
    await expect(modal.getByTestId("plan-entry")).toHaveCount(2);
    await expect(modal.getByTestId("plan-preview-title")).toHaveText("Next plan: #2");
    await expect(modal.getByTestId("target-text")).toContainText("09:20");
    await expect(modal.getByLabel("Late Charging")).toHaveValue("7200");
  });
});

test.describe("plan strategy", async () => {
  test("no dynamic tariff: options disabled", async ({ page }) => {
    await restart(CONFIG_NO_TARIFF);
    await page.goto("/");
    const lp1 = await page.getByTestId("loadpoint").first();
    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = page.getByTestId("charging-plan-modal");
    await expect(modal.getByTestId("static-plan-active")).toBeVisible();

    const strategy = modal.getByTestId("plan-strategy");
    await expect(strategy).toContainText("right before departure");
    await strategy.getByRole("button").click();
    await expect(modal.getByLabel("Optimization")).toBeDisabled();
    await expect(modal.getByLabel("Optimization")).toHaveText("none");
    await expect(modal.getByLabel("Late Charging")).toBeDisabled();
    await expect(modal.getByLabel("Late Charging")).toHaveText("everything");
    await expect(strategy).toContainText("Requires a dynamic tariff or CO₂ forecast.");
  });

  test("co2 tariff: cleanest instead of cheapest", async ({ page }) => {
    await restart(CONFIG_CO2);
    await page.goto("/");
    const lp1 = await page.getByTestId("loadpoint").first();
    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = page.getByTestId("charging-plan-modal");

    await expect(modal.getByTestId("plan-strategy")).toContainText("cleanest");

    // collapsed selects must not be interactive
    await expect(modal.getByLabel("Optimization")).not.toBeVisible();
    await expect(modal.getByLabel("Late Charging")).not.toBeVisible();

    await modal.getByTestId("plan-strategy").getByRole("button", { name: "cleanest" }).click();

    const optimization = modal.getByLabel("Optimization");
    await expect(optimization).toBeVisible();
    await expect(optimization.getByRole("option", { name: "cleanest" })).toHaveCount(1);
    await expect(modal.getByTestId("plan-strategy")).toContainText("cleanest slots");

    await optimization.selectOption("continuous");
    await expect(modal.getByTestId("plan-strategy")).toContainText("cleanest uninterrupted series");
  });

  test("late charging everything: optimization disabled", async ({ page }) => {
    await page.goto("/");
    const lp1 = await page.getByTestId("loadpoint").first();
    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();
    const modal = page.getByTestId("charging-plan-modal");
    const strategy = modal.getByTestId("plan-strategy");
    await strategy.getByRole("button", { name: "cheapest" }).click();

    await modal.getByLabel("Late Charging").selectOption("everything");
    await expect(modal.getByLabel("Optimization")).toBeDisabled();
    await expect(modal.getByLabel("Optimization")).toHaveText("none");
    await expect(strategy).toContainText("All charging happens right before departure.");

    await modal.getByLabel("Late Charging").selectOption("no");
    await expect(modal.getByLabel("Optimization")).toBeEnabled();
    await expect(strategy).toContainText("cheapest slots");
  });

  test("visible and functional on mobile", async ({ page }) => {
    await page.goto("/");

    // Set mobile viewport
    await page.setViewportSize(mobile);

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan").getByRole("button", { name: "none" }).click();

    const modal = page.getByTestId("charging-plan-modal");

    // Strategy summary should be visible on mobile
    await expect(modal.getByTestId("plan-strategy")).toContainText("cheapest");

    // Open strategy panel
    await modal.getByTestId("plan-strategy").getByRole("button", { name: "cheapest" }).click();

    // Strategy controls should be visible and functional
    await expect(modal.getByLabel("Optimization")).toBeVisible();
    await expect(modal.getByLabel("Late Charging")).toBeVisible();

    // Test changing strategy on mobile
    await modal.getByLabel("Optimization").selectOption("true");
    await modal.getByLabel("Late Charging").selectOption("1 hour");

    // Verify the selections work
    await expect(modal.getByLabel("Optimization")).toHaveValue("true");
    await expect(modal.getByLabel("Late Charging")).toHaveValue("3600");
  });

  test("ui loadpoint keeps late charging", async ({ page }) => {
    const lp = page.getByTestId("loadpoint").last();
    const planButton = lp.getByTestId("charging-plan").getByRole("button", { name: "none" });
    const modal = page.getByTestId("charging-plan-modal");
    const lpModal = page.getByTestId("loadpoint-modal");

    await page.goto("/#/config");
    await newLoadpoint(page, "Garage");
    await addDemoCharger(page);
    await finishLoadpoint(page);
    await restart(CONFIG);

    // guest vehicle: energy plan, strategy is stored with the loadpoint
    await page.goto("/");
    await planButton.click();
    await modal.getByRole("button", { name: "Strategy" }).click();
    await modal.getByLabel("Late Charging").selectOption("1 hour");
    await modal.getByRole("button", { name: "Strategy" }).click();
    await expect(modal.getByText("1 hour before")).toBeVisible();
    await modal.getByRole("button", { name: "Close", exact: true }).click();
    await expectModalHidden(modal);

    // save loadpoint config and restart
    await page.goto("/#/config");
    await lp.getByRole("button", { name: "edit" }).click();
    await expect(lpModal.getByLabel("Title")).toHaveValue("Garage");
    await lpModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(lpModal);
    await restart(CONFIG);

    await page.goto("/");
    await planButton.click();
    await expect(modal.getByText("1 hour before")).toBeVisible();
  });
});

test.describe("pause repeating plans", async () => {
  test("pause and resume repeating plans UI interaction", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan-button").click();
    const modal = await page.getByTestId("charging-plan-modal").first();

    // Add repeating plan
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan = modal.getByTestId("plan-entry").nth(1);
    await plan.getByTestId("repeating-plan-active").click();

    // Verify Pause button is visible and enabled
    const pauseBtn = modal.getByTestId("repeating-plan-pause");
    await expect(pauseBtn).toBeVisible();
    await expect(pauseBtn).toBeEnabled();

    // Click Pause to open presets dropdown / modal
    await pauseBtn.click();

    // Verify preset options ("Until tomorrow 10:00" / "Tomorrow 08:00", "Until Friday 18:00", "Until Sunday 18:00")
    const presetTomorrow = modal.getByTestId("pause-preset-tomorrow");
    if (await presetTomorrow.isVisible()) {
      await presetTomorrow.click();
    } else {
      const presetOption = modal
        .getByRole("button", { name: /tomorrow|24h|friday|sunday/i })
        .first();
      await presetOption.click();
    }

    // Verify status badge / banner appears with paused status
    const pausedBadge = modal.getByTestId("repeating-plan-paused-badge");
    await expect(pausedBadge).toBeVisible();
    await expect(pausedBadge).toContainText(/Paused until/i);

    // Verify Resume button is visible
    const resumeBtn = modal.getByTestId("repeating-plan-resume");
    await expect(resumeBtn).toBeVisible();

    // Click Resume
    await resumeBtn.click();

    // Verify status badge is removed and Pause button is restored
    await expect(pausedBadge).not.toBeVisible();
    await expect(modal.getByTestId("repeating-plan-pause")).toBeVisible();
  });

  test("pause and resume UI on mobile viewport", async ({ page }) => {
    await page.setViewportSize(mobile);
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan-button").click();
    const modal = await page.getByTestId("charging-plan-modal").first();

    // Add repeating plan
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan = modal.getByTestId("plan-entry").nth(1);
    await plan.getByTestId("repeating-plan-active").click();

    // Pause on mobile
    const pauseBtn = modal.getByTestId("repeating-plan-pause");
    await expect(pauseBtn).toBeVisible();
    await pauseBtn.click();

    const presetTomorrow = modal.getByTestId("pause-preset-tomorrow");
    if (await presetTomorrow.isVisible()) {
      await presetTomorrow.click();
    } else {
      const presetOption = modal
        .getByRole("button", { name: /tomorrow|24h|friday|sunday/i })
        .first();
      await presetOption.click();
    }

    const pausedBadge = modal.getByTestId("repeating-plan-paused-badge");
    await expect(pausedBadge).toBeVisible();

    const resumeBtn = modal.getByTestId("repeating-plan-resume");
    await expect(resumeBtn).toBeVisible();
    await resumeBtn.click();

    await expect(pausedBadge).not.toBeVisible();
    await expect(modal.getByTestId("repeating-plan-pause")).toBeVisible();
  });

  test("suppressed charging and slot allocation during pause horizon", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    const tomorrow = getWeekday(1);
    const tomorrowShort = getWeekday(1, "short");
    await lp1.getByTestId("charging-plan-button").click();
    const modal = await page.getByTestId("charging-plan-modal").first();

    // Configure repeating plan for tomorrow at 07:00 (target SoC 80%)
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan2 = modal.getByTestId("plan-entry").nth(1);
    const days2 = plan2.getByTestId("repeating-plan-weekdays");
    await days2.click();
    await days2.getByRole("checkbox", { name: "Select all" }).click();
    await days2.getByRole("checkbox", { name: "Select all" }).click();
    await days2.getByRole("checkbox", { name: tomorrow }).check();
    await days2.click(); // close dropdown
    await plan2.getByTestId("repeating-plan-time").fill("07:00");
    await plan2.getByTestId("repeating-plan-soc").selectOption("80%");
    await plan2.getByTestId("repeating-plan-active").click();

    // Pause repeating plans until tomorrow 08:00
    const pauseBtn = modal.getByTestId("repeating-plan-pause");
    await expect(pauseBtn).toBeVisible();
    await pauseBtn.click();

    const presetTomorrow = modal.getByTestId("pause-preset-tomorrow");
    if (await presetTomorrow.isVisible()) {
      await presetTomorrow.click();
    } else {
      const presetOption = modal
        .getByRole("button", { name: /tomorrow|24h|friday|sunday/i })
        .first();
      await presetOption.click();
    }

    // Verify status badge appears
    await expect(modal.getByTestId("repeating-plan-paused-badge")).toBeVisible();

    // Verify repeating plan is suppressed: next occurrence is pushed beyond pausedUntil (not tomorrow 07:00)
    await expect(modal.getByTestId("plan-preview-title")).toHaveText(/Next plan: #2/i);
    await expect(modal.getByTestId("target-text")).not.toContainText(`${tomorrowShort} 7:00`);

    // 4. Configure an independent one-off static plan for tomorrow 20:00 (target SoC 90%)
    const plan1 = modal.getByTestId("plan-entry").nth(0);
    await plan1.getByTestId("static-plan-day").selectOption({ index: 1 });
    await plan1.getByTestId("static-plan-time").fill("20:00");
    await plan1.getByTestId("static-plan-soc").selectOption("90%");
    await plan1.getByTestId("static-plan-active").click();

    // Verify static plan is active
    await expect(modal.getByTestId("plan-preview-title")).toHaveText(/Next plan: #1|Active plan/i);
    await expect(modal.getByTestId("target-text")).toContainText("20:00");

    // 5. Deactivate static plan
    await plan1.getByTestId("static-plan-active").click();

    // 6. Resume repeating plans manually and verify slot allocation immediately reappears
    const resumeBtn = modal.getByTestId("repeating-plan-resume");
    await expect(resumeBtn).toBeVisible();
    await resumeBtn.click();

    await expect(modal.getByTestId("repeating-plan-paused-badge")).not.toBeVisible();
    await expect(modal.getByTestId("plan-preview-title")).toHaveText(/Next plan: #2|Next plan/i);
    await expect(modal.getByTestId("target-text")).toContainText("07:00");
  });

  test("custom date/time picker selection", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan-button").click();
    const modal = await page.getByTestId("charging-plan-modal").first();

    // Add repeating plan
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan = modal.getByTestId("plan-entry").nth(1);
    await plan.getByTestId("repeating-plan-active").click();

    // Open pause dropdown
    const pauseBtn = modal.getByTestId("repeating-plan-pause");
    await expect(pauseBtn).toBeVisible();
    await pauseBtn.click();

    // Open custom picker
    const customPresetBtn = modal.getByTestId("pause-preset-custom");
    await expect(customPresetBtn).toBeVisible();
    await customPresetBtn.click();

    // Verify custom inputs are visible
    const customDateInput = modal.getByTestId("pause-custom-date");
    const customTimeInput = modal.getByTestId("pause-custom-time");
    const customApplyBtn = modal.getByTestId("pause-custom-apply");

    await expect(customDateInput).toBeVisible();
    await expect(customTimeInput).toBeVisible();
    await expect(customApplyBtn).toBeVisible();

    // Select future date and time
    const futureDate = new Date();
    futureDate.setDate(futureDate.getDate() + 3);
    const futureDateIso = futureDate.toISOString().slice(0, 10);

    await customDateInput.fill(futureDateIso);
    await customTimeInput.fill("16:30");

    // Apply custom pause
    await customApplyBtn.click();

    // Verify status badge shows paused until time
    const pausedBadge = modal.getByTestId("repeating-plan-paused-badge");
    await expect(pausedBadge).toBeVisible();
    await expect(pausedBadge).toContainText(/Paused until/i);
    await expect(pausedBadge).toContainText("16:30");

    // Resume repeating plans
    const resumeBtn = modal.getByTestId("repeating-plan-resume");
    await expect(resumeBtn).toBeVisible();
    await resumeBtn.click();

    // Verify pause is cleared
    await expect(pausedBadge).not.toBeVisible();
    await expect(modal.getByTestId("repeating-plan-pause")).toBeVisible();
  });

  test("complete multi-vehicle pause/resume UX workflow and plan isolation", async ({ page }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();

    // 1. On the main dashboard, select Vehicle 1 ("Vehicle with SoC with Capacity") on the loadpoint
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    // 2. Open the charging plan modal for Vehicle 1
    await lp1.getByTestId("charging-plan-button").click();
    const modal = page.getByTestId("charging-plan-modal").first();
    await expect(modal).toBeVisible();

    // 3. Set a repeating plan and click Pause (choose a preset, e.g. "Tomorrow 10:00")
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan1 = modal.getByTestId("plan-entry").nth(1);
    await plan1.getByTestId("repeating-plan-active").click();

    const pauseBtn1 = modal.getByTestId("repeating-plan-pause");
    await expect(pauseBtn1).toBeVisible();
    await expect(pauseBtn1).toBeEnabled();
    await pauseBtn1.click();

    const presetTomorrow = modal.getByTestId("pause-preset-tomorrow");
    if (await presetTomorrow.isVisible()) {
      await presetTomorrow.click();
    } else {
      const presetOption = modal
        .getByRole("button", { name: /tomorrow|24h|friday|sunday/i })
        .first();
      await presetOption.click();
    }

    // 4. Verify the amber "Paused until..." badge appears for Vehicle 1
    const pausedBadge1 = modal.getByTestId("repeating-plan-paused-badge");
    await expect(pausedBadge1).toBeVisible();
    await expect(pausedBadge1).toContainText(/Paused until/i);

    // 5. Close the modal
    await modal.getByRole("button", { name: "Close", exact: true }).click();
    await expect(modal).not.toBeVisible();

    // 6. On the main dashboard loadpoint, switch the vehicle dropdown to Vehicle 2 ("Vehicle with SoC with Massive Capacity")
    await selectVehicle(lp1, "Vehicle with SoC with Massive Capacity");

    // 7. Open the charging plan modal for Vehicle 2
    await lp1.getByTestId("charging-plan-button").click();
    await expect(modal).toBeVisible();

    // 8. Set a repeating plan on Vehicle 2
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan2 = modal.getByTestId("plan-entry").nth(1);
    await plan2.getByTestId("repeating-plan-time").fill("08:30");
    await plan2.getByTestId("repeating-plan-active").click();

    // 9. Verify that Vehicle 2 is NOT paused (Pause button is visible, no pause banner)
    await expect(modal.getByTestId("repeating-plan-paused-badge")).not.toBeVisible();
    const pauseBtn2 = modal.getByTestId("repeating-plan-pause");
    await expect(pauseBtn2).toBeVisible();
    await expect(pauseBtn2).toBeEnabled();

    // 10. Click Pause on Vehicle 2 with a different preset (e.g. Friday 18:00 or 48h)
    await pauseBtn2.click();
    const presetFriday = modal.getByTestId("pause-preset-friday");
    if (await presetFriday.isVisible()) {
      await presetFriday.click();
    } else {
      const presetSunday = modal.getByTestId("pause-preset-sunday");
      if (await presetSunday.isVisible()) {
        await presetSunday.click();
      } else {
        const preset48h = modal.getByTestId("pause-preset-48h");
        await preset48h.click();
      }
    }

    // 11. Verify Vehicle 2 now shows its own "Paused until..." banner
    const pausedBadge2 = modal.getByTestId("repeating-plan-paused-badge");
    await expect(pausedBadge2).toBeVisible();
    await expect(pausedBadge2).toContainText(/Paused until/i);

    // 12. Close the modal
    await modal.getByRole("button", { name: "Close", exact: true }).click();
    await expect(modal).not.toBeVisible();

    // 13. Switch back to Vehicle 1 on the loadpoint
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    // 14. Open the plan modal, verify Vehicle 1 is still paused, and click Resume
    await lp1.getByTestId("charging-plan-button").click();
    await expect(modal).toBeVisible();

    await expect(modal.getByTestId("repeating-plan-paused-badge")).toBeVisible();
    await expect(modal.getByTestId("repeating-plan-paused-badge")).toContainText(/Paused until/i);

    const resumeBtn1 = modal.getByTestId("repeating-plan-resume");
    await expect(resumeBtn1).toBeVisible();
    await resumeBtn1.click();

    // Verify Vehicle 1 is unpaused and Pause button is restored
    await expect(modal.getByTestId("repeating-plan-paused-badge")).not.toBeVisible();
    await expect(modal.getByTestId("repeating-plan-pause")).toBeVisible();

    // 15. Close the modal
    await modal.getByRole("button", { name: "Close", exact: true }).click();
    await expect(modal).not.toBeVisible();

    // 16. Switch back to Vehicle 2, open the plan modal, and verify Vehicle 2 remains paused
    await selectVehicle(lp1, "Vehicle with SoC with Massive Capacity");

    await lp1.getByTestId("charging-plan-button").click();
    await expect(modal).toBeVisible();

    await expect(modal.getByTestId("repeating-plan-paused-badge")).toBeVisible();
    await expect(modal.getByTestId("repeating-plan-paused-badge")).toContainText(/Paused until/i);
    await expect(modal.getByTestId("repeating-plan-resume")).toBeVisible();
    await expect(modal.getByTestId("repeating-plan-pause")).not.toBeVisible();
  });

  test("pause preset persistence and remembered selection across modal interactions", async ({
    page,
  }) => {
    await page.goto("/");

    const lp1 = await page.getByTestId("loadpoint").first();
    await selectVehicle(lp1, "Vehicle with SoC with Capacity");

    await lp1.getByTestId("charging-plan-button").click();
    const modal = page.getByTestId("charging-plan-modal").first();
    await expect(modal).toBeVisible();

    // Add repeating plan
    await modal.getByRole("button", { name: "Add repeating plan" }).click();
    const plan = modal.getByTestId("plan-entry").nth(1);
    await plan.getByTestId("repeating-plan-active").click();

    // 1. Verify quick preset selection updates lastPausePreset in settings / localStorage
    const pauseBtn = modal.getByTestId("repeating-plan-pause");
    await expect(pauseBtn).toBeVisible();
    await pauseBtn.click();

    const tomorrowBtn = modal.getByTestId("pause-preset-tomorrow");
    await expect(tomorrowBtn).toBeVisible();
    await tomorrowBtn.click();

    // Check localStorage
    let storedPreset = await page.evaluate(() => localStorage["last_pause_preset"]);
    expect(storedPreset).toBe("tomorrow");

    // Resume repeating plan
    const resumeBtn = modal.getByTestId("repeating-plan-resume");
    await expect(resumeBtn).toBeVisible();
    await resumeBtn.click();

    // 2. Open pause dropdown again: verify remembered preset has 'active' class
    await pauseBtn.click();
    await expect(modal.getByTestId("pause-preset-tomorrow")).toHaveClass(/active/);
    await expect(modal.getByTestId("pause-preset-friday")).not.toHaveClass(/active/);

    // Select another preset (e.g. friday)
    const fridayBtn = modal.getByTestId("pause-preset-friday");
    await fridayBtn.click();

    storedPreset = await page.evaluate(() => localStorage["last_pause_preset"]);
    expect(storedPreset).toBe("friday");

    // Resume
    await resumeBtn.click();

    // 3. Select custom date/time and verify lastPausePreset is not overwritten
    await pauseBtn.click();
    await expect(modal.getByTestId("pause-preset-friday")).toHaveClass(/active/);
    await expect(modal.getByTestId("pause-preset-tomorrow")).not.toHaveClass(/active/);

    await modal.getByTestId("pause-preset-custom").click();
    const futureDate = new Date();
    futureDate.setDate(futureDate.getDate() + 4);
    await modal.getByTestId("pause-custom-date").fill(futureDate.toISOString().slice(0, 10));
    await modal.getByTestId("pause-custom-time").fill("15:00");
    await modal.getByTestId("pause-custom-apply").click();

    // Verify localStorage still remembers "friday"
    storedPreset = await page.evaluate(() => localStorage["last_pause_preset"]);
    expect(storedPreset).toBe("friday");

    // Resume and verify friday remains active on subsequent open
    await resumeBtn.click();
    await pauseBtn.click();
    await expect(modal.getByTestId("pause-preset-friday")).toHaveClass(/active/);
  });
});
