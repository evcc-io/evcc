import { test, expect, type Locator, type Page } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalVisible } from "./utils";

test.use({ baseURL: baseUrl() });

const from = "2026-09-15T00:00:00+02:00";
const to = "2026-09-16T00:00:00+02:00";

test.beforeAll(async () => {
  await start(undefined, "energy.sql");
});
test.afterAll(async () => {
  await stop();
});

test.describe("api", () => {
  test("flows and costs", async ({ request }) => {
    const res = await request.get(`${baseUrl()}/api/history/flow`, {
      params: { from, to, aggregate: "day" },
    });
    expect(res.ok()).toBeTruthy();

    const data = await res.json();
    // what reached home and loadpoint is priced: self-produced at feed-in 0.10, grid at ø 0.30
    // battery: 0.9 kWh stock at 0.10/0.9, the uncovered 0.1 kWh at feed-in, all of it solar
    const priced = (cost: number, pricedEnergy: number) => ({
      cost: expect.closeTo(cost, 6),
      pricedEnergy,
    });
    expect(data.flows).toEqual([
      { from: "pv", to: "home", energy: 1, ...priced(0.1, 1), pvEnergy: 1 },
      { from: "pv", to: "battery", energy: 1 },
      { from: "pv", to: "loadpoint", energy: 1, ...priced(0.1, 1), pvEnergy: 1 },
      { from: "pv", to: "export", energy: 1 },
      { from: "battery", to: "home", energy: 1, ...priced(0.11, 1), pvEnergy: 1 },
      { from: "grid", to: "loadpoint", energy: 2, ...priced(0.6, 2) },
    ]);
    // import 2 kWh × 0.30, export 1 kWh × 0.10
    expect(data.cost.import).toBeCloseTo(0.6, 6);
    expect(data.cost.export).toBeCloseTo(0.1, 6);
    expect(data.cost.avgGrid).toBeCloseTo(0.3, 6);
    expect(data.co2.baseline).toBeCloseTo(2, 6);

    // the same per bucket, here a single day
    expect(data.buckets).toEqual([
      {
        start: from,
        flows: [
          { from: "pv", to: "home", energy: 1 },
          { from: "pv", to: "battery", energy: 1 },
          { from: "pv", to: "loadpoint", energy: 1 },
          { from: "pv", to: "export", energy: 1 },
          { from: "battery", to: "home", energy: 1 },
          { from: "grid", to: "loadpoint", energy: 2 },
        ],
      },
    ]);
  });

  test("flow needs an aggregate", async ({ request }) => {
    const res = await request.get(`${baseUrl()}/api/history/flow`, { params: { from, to } });
    expect(res.status()).toBe(400);
  });

  test("tariffs", async ({ request }) => {
    const res = await request.get("/api/history/tariffs", {
      params: { from: "2026-09-15T00:00:00+02:00", to: "2026-09-16T00:00:00+02:00" },
    });
    expect(res.ok()).toBeTruthy();
    const data = await res.json();
    expect(data).toHaveLength(4);
    expect(data[3].grid).toBeCloseTo(0.35, 6);
    expect(data[3].feedin).toBeCloseTo(0.1, 6);
  });

  test("empty period", async ({ request }) => {
    const res = await request.get(`${baseUrl()}/api/history/flow`, {
      params: {
        from: "2026-01-01T00:00:00+01:00",
        to: "2026-01-02T00:00:00+01:00",
        aggregate: "day",
      },
    });
    expect(res.ok()).toBeTruthy();
    const data = await res.json();
    expect(data.flows ?? []).toHaveLength(0);
    expect(data.cost).toBeUndefined();
  });
});

test.describe("page", () => {
  test("flow chart and stats", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=9&day=15");
    const card = page.getByRole("region", { name: "Overview" });
    await expect(card).toBeVisible();

    // stacked areas with legend by default, usage and sankey behind the toggle
    await expect(card.getByText("Grid export")).toBeVisible();
    await card.getByTitle("Usage").click();
    await expect(card.getByText("Consumption")).toBeVisible();
    await expect(card.getByText("Carport")).toBeVisible();
    await expect(card.getByText("Battery")).toBeVisible();
    await card.getByTitle("Energy flow").click();
    const chart = card.getByTestId("flow-chart");
    await expect(chart.getByText("Production")).toBeVisible();
    await expect(chart.getByText("Consumption")).toBeVisible();
    await expect(chart.getByText("Charging")).toBeVisible();
    await expect(chart.getByText("Grid export")).toBeVisible();

    // autarky 1 - 2/5, grid import 2 kWh and export 1 kWh
    await expect(page.getByTestId("energy-stat-autarky")).toContainText("60%");
    const grid = page.getByRole("region", { name: "Grid" });
    await expect(grid).toContainText("Import");
    await expect(grid).toContainText("2.0 kWh");
    await expect(grid).toContainText("Export");
    await expect(grid).toContainText("1.0 kWh");
    // priced: cost and revenue beside the energy, the average price in the summary
    await expect(grid.getByTestId("energy-stat-gridImport")).toContainText("0.60 €");
    await expect(grid.getByTestId("energy-stat-gridExport")).toContainText("0.10 €");
    const gridCost = page.getByTestId("energy-stat-gridCost");
    await expect(gridCost).toContainText("0.60 €");
    await expect(gridCost).toContainText("ø 30.0 ct/kWh");
    // every defined price is in the legend, the import price moves between 25 and 35 ct
    await expect(grid).toContainText("Import price");
    await expect(grid).toContainText("25.0 – 35.0 ct/kWh");
    await expect(grid).toContainText("Export price");
    await expect(grid).toContainText("10.0 ct/kWh");

    // pv 4 kWh vs forecast 3.2 kWh, self-consumption 1 - 1/4, accuracy 3.2/4
    const production = page.getByRole("region", { name: "Production" });
    await expect(production).toContainText("4.0 kWh");
    const forecastLegend = production.getByRole("button", { name: "Forecast 3.2 kWh" });
    await expect(forecastLegend).toBeVisible();
    const selfConsumed = page.getByTestId("energy-stat-selfConsumed");
    await expect(selfConsumed).toContainText("Self-consumed");
    await expect(selfConsumed).toContainText("75%");
    const forecast = page.getByTestId("energy-stat-forecast");
    await expect(forecast).toContainText("Forecast");
    await expect(forecast).toContainText("80%");
    await expect(forecast).toContainText("accuracy");
    // tile and legend entry switch the gap view together
    await expect(forecast).toHaveAttribute("aria-pressed", "false");
    await forecastLegend.click();
    await expect(forecast).toHaveAttribute("aria-pressed", "true");
    await forecast.click();
    await expect(forecast).toHaveAttribute("aria-pressed", "false");

    // battery 1 kWh charged, 1 kWh discharged
    const battery = page.getByRole("region", { name: "Battery" });
    await expect(battery).toContainText("Charged");
    await expect(battery).toContainText("Discharged");

    // charging card with the loadpoint's 3 kWh
    const charging = page.getByRole("region", { name: "Charging" });
    await expect(charging.getByRole("heading")).toContainText("Charging");
    await expect(charging.getByRole("heading")).toContainText("Carport");
    await expect(charging.getByTestId("energy-stat-energy")).toContainText("3.0 kWh");

    // additional meter outside the balance
    const meters = page.getByRole("region", { name: "Additional meters" });
    await expect(meters).toContainText("Pool");
    await expect(meters).toContainText("300 Wh");

    // fixture has no consumer meters, the house consumption stands alone
    const consumers = page.getByRole("region", { name: "Consumption" });
    await expect(consumers.getByRole("heading", { name: "Consumption" })).toBeVisible();
    await expect(consumers.getByTestId("energy-stat-energy")).toContainText("2.0 kWh");

    // savings 1.50 - 0.91
    await expect(page.getByTestId("energy-stat-savings")).toContainText("0.59 €");
    // co2 saved 2 kg - 0.8 kg
    await expect(page.getByTestId("energy-stat-co2")).toContainText("1 kg");
  });

  // the overview grid must cover every series, not only the slots of the
  // first grid/pv series. Solar sorts first and has no rows at night and on
  // days 16 and 18, where grid import and battery discharge happen
  test("overview covers slots of every series", async ({ page }) => {
    const legend = (label: string) =>
      page
        .getByRole("region", { name: "Overview" })
        .getByRole("listitem")
        .filter({ hasText: label });

    await page.goto("/#/energy?year=2026&month=9&day=15");
    await expect(legend("Grid import")).toContainText("2.0 kWh");
    await expect(legend("Battery discharge")).toContainText("1.0 kWh");

    await page.goto("/#/energy?period=month&year=2026&month=9");
    await expect(legend("Grid import")).toContainText("3.0 kWh");
    await expect(legend("Battery discharge")).toContainText("2.0 kWh");
  });

  // October: the battery is charged with 2 kWh from the grid on the 10th and
  // with 1 kWh of solar on the 11th
  test("grid charging is no solar battery charge", async ({ page }) => {
    const legend = (label: string) =>
      page
        .getByRole("region", { name: "Overview" })
        .getByRole("listitem")
        .filter({ hasText: label });

    await page.goto("/#/energy?period=month&year=2026&month=10");
    await expect(legend("Battery charge")).toContainText("1.0 kWh");
    await expect(legend("Direct use")).toContainText("2.0 kWh");
    await expect(legend("Grid export")).toContainText("2.0 kWh");

    // the year adds September to it: 1 kWh charged, 3 kWh used directly, 1 kWh exported
    await page.goto("/#/energy?period=year&year=2026");
    await expect(legend("Battery charge")).toContainText("2.0 kWh");
    await expect(legend("Direct use")).toContainText("5.0 kWh");
    await expect(legend("Grid export")).toContainText("3.0 kWh");
  });

  // plot area spans the chart width minus 36px on either side, 96 slots a day
  const slotX = (width: number, slot: number, slots = 96) =>
    36 + ((width - 72) * (slot + 0.5)) / slots;

  const selectSlots = async (
    page: Page,
    chart: Locator,
    first: number,
    last: number,
    slots = 96
  ) => {
    await chart.scrollIntoViewIfNeeded();
    const box = await chart.boundingBox();
    if (!box) throw new Error("chart not visible");
    const move = (slot: number) =>
      page.mouse.move(box.x + slotX(box.width, slot, slots), box.y + box.height / 2);
    await move(first);
    await page.mouse.down();
    await move(last);
    await page.mouse.up();
  };

  test("production tooltip with forecast", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=9&day=15");
    // 12:00: 2 kWh produced, 1.6 kWh forecast, as average power
    const chart = page.getByRole("region", { name: "Production" }).getByTestId("group-chart-pv");
    const box = await chart.boundingBox();
    if (!box) throw new Error("chart not visible");
    await chart.hover({ position: { x: slotX(box.width, 48), y: box.height / 2 } });
    const tooltip = page.getByRole("table");
    await expect(tooltip.getByRole("columnheader")).toHaveText("12:00 – 12:15");
    await expect(
      tooltip.getByRole("row", { name: "Production 2.0 kWh 8.0 kW", exact: true })
    ).toBeVisible();
    await expect(
      tooltip.getByRole("row", { name: "Forecast 1.6 kWh 6.4 kW", exact: true })
    ).toBeVisible();
  });

  test("select quarters across charts", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=9&day=15");
    const pv = page.getByTestId("group-chart-pv");
    const battery = page.getByTestId("group-chart-battery");
    const grid = page.getByTestId("group-chart-grid");
    const tooltip = page.getByRole("table");
    await selectSlots(page, pv, 49, 48);
    const clear = { name: "Clear selection 12:00 – 12:30" };
    await expect(pv.getByRole("button", clear)).toBeVisible();
    await expect(battery.getByRole("button", clear)).toBeVisible();
    await expect(page.getByTestId("group-chart-consumer").getByRole("button", clear)).toBeVisible();
    await expect(tooltip.getByRole("row", { name: "Production 4.0 kWh 8.0 kW" })).toBeVisible();
    await expect(tooltip.getByRole("row", { name: "Forecast 3.2 kWh 6.4 kW" })).toBeVisible();
    await battery.hover({
      position: { x: slotX((await battery.boundingBox())!.width, 48), y: 80 },
    });
    await expect(tooltip.getByRole("row", { name: "1.0 kWh 0.0 kWh 50% → 60%" })).toBeVisible();
    await expect(tooltip).toHaveCount(1);
    await expect(tooltip.getByRole("columnheader")).toHaveText("12:00 – 12:30 30 min", {
      useInnerText: true,
    });
    await page.keyboard.press("Escape");
    await expect(page.getByRole("button", clear)).toHaveCount(0);
    await selectSlots(page, pv, 88, 89);
    await grid.hover({ position: { x: slotX((await grid.boundingBox())!.width, 89), y: 80 } });
    await expect(tooltip).toContainText("22:00 – 22:30");
    await expect(tooltip.getByRole("row", { name: "Amount" })).toContainText("0.60 €");
    await expect(tooltip.getByRole("row", { name: "Price" })).toContainText("30.0 ct/kWh");
    await grid.getByRole("button", { name: "Clear selection 22:00 – 22:30" }).click();
    await expect(pv.getByRole("button")).toHaveCount(0);
  });

  test("usage selection combines both consumption series", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=9&day=15");
    const overview = page.getByRole("region", { name: "Overview" });
    await overview.getByTitle("Usage").click();
    // Consumption sits above the baseline at noon and below it at night.
    await selectSlots(page, overview.getByTestId("group-chart-meter"), 48, 89);
    const tooltip = page.getByRole("table");
    await expect(
      tooltip.getByRole("row", { name: "Consumption 2.0 kWh", exact: true })
    ).toBeVisible();
    await expect(tooltip.getByRole("row", { name: "Carport 3.0 kWh", exact: true })).toBeVisible();
    await expect(tooltip).toContainText("Incomplete data");
    await expect(tooltip).not.toContainText("Power");
  });

  test("select days across charts", async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-11-01T12:00:00+01:00"));
    await page.goto("/#/energy?period=month&year=2026&month=9");
    const grid = page.getByTestId("group-chart-grid");
    const pv = page.getByTestId("group-chart-pv");
    const tooltip = page.getByRole("table");
    await selectSlots(page, grid, 14, 16, 30);
    const range = "Tue, Sep 15 – Thu, Sep 17";
    await expect(pv.getByRole("button", { name: `Clear selection ${range}` })).toBeVisible();
    await expect(tooltip.getByRole("columnheader")).toHaveText(
      `${range} 3 days · ø over 2 days Incomplete prices`,
      {
        useInnerText: true,
      }
    );
    await expect(tooltip.getByRole("row", { name: "Energy 1.0 kWh 3.0 kWh" })).toBeVisible();
    await expect(tooltip.getByRole("row", { name: "ø per day 500 Wh 1.5 kWh" })).toBeVisible();
    await expect(tooltip.getByRole("row", { name: "Amount" })).toContainText("0.60 €");
    await expect(tooltip.getByRole("row", { name: "ø Price" })).toContainText("30.0 ct/kWh");
    await pv.hover({ position: { x: slotX((await pv.boundingBox())!.width, 14, 30), y: 80 } });
    await expect(tooltip.getByRole("row", { name: "Production 5.0 kWh 2.5 kWh" })).toBeVisible();
    await expect(
      tooltip.getByRole("row", { name: "Forecast (1/3) 3.2 kWh 3.2 kWh" })
    ).toBeVisible();
    await expect(tooltip).not.toContainText("Power");
    await page.keyboard.press("Escape");
    await pv.click({ position: { x: slotX((await pv.boundingBox())!.width, 14, 30), y: 80 } });
    await expect(page).toHaveURL(/day=15/);
  });

  test("daily consumption with complete readings", async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-11-01T12:00:00+01:00"));
    await page.goto("/#/energy?period=month&year=2026&month=10");
    const tooltip = page.getByRole("table");
    await selectSlots(page, page.getByTestId("group-chart-consumer"), 9, 10, 31);
    await expect(tooltip.getByRole("columnheader")).toHaveText("Sat, Oct 10 – Sun, Oct 11 2 days", {
      useInnerText: true,
    });
    await expect(tooltip).toContainText("ø per day");
    await expect(tooltip.getByRole("row", { name: "3.0 kWh 1.5 kWh" })).toBeVisible();
  });

  test("select months across charts", async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-11-01T12:00:00+01:00"));
    await page.goto("/#/energy?period=year&year=2026");
    const pv = page.getByTestId("group-chart-pv");
    const battery = page.getByTestId("group-chart-battery");
    const tooltip = page.getByRole("table");
    await selectSlots(page, pv, 9, 8, 12);
    const clear = battery.getByRole("button", { name: "Clear selection Sep – Oct" });
    await expect(clear).toBeVisible();
    await expect(tooltip.getByRole("columnheader")).toHaveText("Sep – Oct 2 months", {
      useInnerText: true,
    });
    await expect(tooltip.getByRole("row", { name: "Production 10.0 kWh 5.0 kWh" })).toBeVisible();
    const position = { x: slotX((await battery.boundingBox())!.width, 8, 12), y: 80 };
    await battery.hover({ position });
    await expect(tooltip.getByRole("row", { name: "4.0 kWh 2.0 kWh" })).toBeVisible();
    await expect(tooltip.getByRole("row", { name: "ø per month 2.0 kWh 1.0 kWh" })).toBeVisible();
    await clear.click();
    await battery.click({ position });
    await expect(page).toHaveURL(/period=month/);
    await expect(page).toHaveURL(/month=9/);
  });

  test("current day contributes only to totals", async ({ page }) => {
    // Already the next day in the browser, still Oct 11 at the site.
    await page.clock.setFixedTime(new Date("2026-10-11T19:00:00+02:00"));
    await page.goto("/#/energy?period=month&year=2026&month=10");
    const pv = page.getByTestId("group-chart-pv");
    const tooltip = page.getByRole("table");
    await selectSlots(page, pv, 9, 10, 31);
    await expect(tooltip.getByRole("columnheader")).toContainText("2 days · ø over 1 day");
    await expect(tooltip.getByRole("row", { name: "5.0 kWh 1.0 kWh" })).toBeVisible();
  });

  test("current month contributes only to totals", async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-10-31T19:00:00+01:00"));
    await page.goto("/#/energy?period=year&year=2026");
    const battery = page.getByTestId("group-chart-battery");
    const tooltip = page.getByRole("table");
    await selectSlots(page, battery, 8, 9, 12);
    await expect(battery.getByRole("button", { name: "Clear selection Sep – Oct" })).toBeVisible();
    await battery.hover({
      position: { x: slotX((await battery.boundingBox())!.width, 8, 12), y: 80 },
    });
    await expect(tooltip.getByRole("columnheader")).toContainText("2 months · ø over 1 month");
    await expect(tooltip.getByRole("row", { name: "Total 4.0 kWh 2.0 kWh" })).toBeVisible();
    await expect(tooltip.getByRole("row", { name: "ø per month 1.0 kWh 2.0 kWh" })).toBeVisible();
  });

  test("no average without completed readings", async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-09-15T18:00:00+02:00"));
    await page.goto("/#/energy?period=month&year=2026&month=9");
    await selectSlots(page, page.getByTestId("group-chart-pv"), 13, 14, 30);
    const tooltip = page.getByRole("table");
    await expect(tooltip.getByRole("columnheader")).toHaveText("Mon, Sep 14 – Tue, Sep 15 2 days", {
      useInnerText: true,
    });
    await expect(tooltip).not.toContainText("ø per day");
  });

  test("interrupted drag keeps the previous selection", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=9&day=15");
    const pv = page.getByTestId("group-chart-pv");
    await selectSlots(page, pv, 48, 49);
    const selection = pv.getByRole("button", { name: "Clear selection 12:00 – 12:30" });
    await expect(selection).toBeVisible();
    await page.mouse.down();
    await pv.hover({ position: { x: slotX((await pv.boundingBox())!.width, 52), y: 80 } });
    await expect(pv.getByRole("button", { name: "Clear selection 12:15 – 13:15" })).toBeVisible();
    await page.evaluate(() => window.dispatchEvent(new Event("blur")));
    await page.mouse.up();
    await expect(selection).toBeVisible();
  });

  test.describe("touch selection", () => {
    test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

    const setupTouch = async (page: Page, slotCount: number) => {
      const pv = page.getByTestId("group-chart-pv");
      await pv.scrollIntoViewIfNeeded();
      const box = await pv.boundingBox();
      if (!box) throw new Error("chart not visible");
      const session = await page.context().newCDPSession(page);
      const touch = (type: "touchStart" | "touchMove" | "touchEnd", ...slots: number[]) =>
        session.send("Input.dispatchTouchEvent", {
          type,
          touchPoints: slots.map((slot, id) => ({
            id,
            x: box.x + slotX(box.width, slot, slotCount),
            y: box.y + box.height / 2,
          })),
        });
      const hold = async (slot: number) => {
        await touch("touchStart", slot);
        await expect(pv.getByRole("button", { name: /Clear selection/ })).toBeVisible();
      };
      return { pv, box, touch, hold };
    };

    test("second finger cancels the preview without opening a day", async ({ page }) => {
      await page.goto("/#/energy?period=month&year=2026&month=9");
      const { pv, touch, hold } = await setupTouch(page, 30);
      await hold(14);
      await touch("touchMove", 16);
      await expect(
        pv.getByRole("button", { name: "Clear selection Tue, Sep 15 – Thu, Sep 17" })
      ).toBeVisible();
      await touch("touchStart", 16, 10);
      await expect(pv.getByRole("button")).toHaveCount(0);
      await touch("touchEnd");
      await expect(page.getByRole("button", { name: /Clear selection/ })).toHaveCount(0);
      await expect(page).toHaveURL(/period=month/);
    });

    test("hold to select, swipe to change day", async ({ page }) => {
      await page.goto("/#/energy?year=2026&month=9&day=15");
      const { pv, box, touch, hold } = await setupTouch(page, 96);
      await hold(48);
      await expect(pv.getByRole("button", { name: "Clear selection 12:00 – 12:15" })).toBeVisible();
      await touch("touchEnd");
      await expect(pv.getByRole("button")).toHaveCount(0);
      await hold(48);
      await touch("touchMove", 72);
      await touch("touchEnd");
      await expect(pv.getByRole("button", { name: "Clear selection 12:00 – 18:15" })).toBeVisible();
      await pv.tap({ position: { x: slotX(box.width, 50), y: box.height / 2 } });
      await expect(page.getByRole("columnheader")).toHaveText(
        "12:00 – 18:15 6 hr, 15 min · Incomplete data",
        { useInnerText: true }
      );
      await page.mouse.wheel(0, 100);
      await expect(page.getByRole("table")).toHaveCount(0);
      await touch("touchStart", 72);
      await touch("touchMove", 32);
      await touch("touchEnd");
      await expect(page).toHaveURL(/day=16/);
      await expect(page.getByRole("button", { name: /Clear selection/ })).toHaveCount(0);
    });
  });

  test("battery soc below the bars", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=9&day=15");
    // 12:00: charging 0.5 kWh at 50%
    const chart = page.getByRole("region", { name: "Battery" }).getByTestId("group-chart-battery");
    const box = await chart.boundingBox();
    if (!box) throw new Error("chart not visible");
    const x = slotX(box.width, 48);
    const tooltip = page.getByRole("table");
    // the bars and the soc panel share one tooltip
    for (const y of [box.height / 3, box.height - 40]) {
      await chart.hover({ position: { x, y } });
      await expect(
        tooltip.getByRole("row", { name: "Charged Discharged Charge", exact: true })
      ).toBeVisible();
      await expect(
        tooltip.getByRole("row", { name: "500 Wh 0 Wh 50%", exact: true })
      ).toBeVisible();
      await page.mouse.move(0, 0);
    }
  });

  test("grid tooltip with cost and effective price", async ({ page }) => {
    await page.goto("/#/energy?period=month&year=2026&month=9");
    // 15th: 2 kWh imported at 0.25 and 0.35, 1 kWh exported at 0.10
    const chart = page.getByRole("region", { name: "Grid" }).getByTestId("group-chart-grid");
    const box = await chart.boundingBox();
    if (!box) throw new Error("chart not visible");
    await chart.hover({ position: { x: slotX(box.width, 14, 30), y: box.height / 2 } });
    const tooltip = page.getByRole("table");
    const amount = tooltip.getByRole("row", { name: "Amount" });
    await expect(amount).toContainText("0.60 €");
    await expect(amount).toContainText("0.10 €");
    const price = tooltip.getByRole("row", { name: "Price" });
    await expect(price).toContainText("30.0 ct/kWh");
    await expect(price).toContainText("10.0 ct/kWh");
  });

  test("flow chart charging and heating", async ({ page }) => {
    const card = page.getByRole("region", { name: "Overview" });
    const chart = card.getByTestId("flow-chart");

    // charger only
    await page.goto("/#/energy?year=2026&month=9&day=15");
    await card.getByTitle("Energy flow").click();
    await expect(chart.getByText("Charging")).toBeVisible();
    await expect(chart.getByText("Heating")).toHaveCount(0);

    // heater only
    await page.goto("/#/energy?year=2026&month=9&day=16");
    await expect(chart.getByText("Heating")).toBeVisible();
    await expect(chart.getByText("Charging")).toHaveCount(0);

    // both
    await page.goto("/#/energy?period=month&year=2026&month=9");
    await expect(chart.getByText("Charging")).toBeVisible();
    await expect(chart.getByText("Heating")).toBeVisible();
  });

  test.describe("sources", () => {
    test("shares and cost", async ({ page }) => {
      // carport 3 kWh: 1 solar at feed-in 0.10, 2 grid at ø 0.30
      await page.goto("/#/energy?year=2026&month=9&day=15");
      const sources = page
        .getByRole("region", { name: "Charging" })
        .getByRole("button", { name: "Sources" });
      await sources.click();
      const modal = page.getByTestId("energy-sources-modal");
      await expectModalVisible(modal);
      await expect(modal.getByRole("heading", { name: "Carport" })).toBeVisible();
      await expect(modal).toContainText("Sep 15, 2026");
      const solar = modal.getByRole("row", { name: "Solar" });
      await expect(solar).toContainText("33%");
      await expect(solar).toContainText("1.0 kWh");
      await expect(solar).toContainText("0.10 €");
      await expect(solar).toContainText("10.0 ct");
      const grid = modal.getByRole("row", { name: "Grid" });
      await expect(grid).toContainText("67%");
      await expect(grid).toContainText("2.0 kWh");
      await expect(grid).toContainText("0.60 €");
      await expect(grid).toContainText("30.0 ct");
      const total = modal.getByRole("row", { name: "Total" });
      await expect(total).toContainText("3.0 kWh");
      await expect(total).toContainText("0.70 €");
    });

    test("no price data", async ({ page }) => {
      // solar only, neither battery nor grid has data that day
      await page.goto("/#/energy?year=2026&month=9&day=17");
      const charging = page.getByRole("region", { name: "Charging" });
      await expect(charging.getByTestId("energy-stat-energy")).toContainText("1.0 kWh");
      const sources = charging.getByRole("button", { name: "Sources" });
      await sources.click();
      const modal = page.getByTestId("energy-sources-modal");
      await expectModalVisible(modal);
      await expect(modal.getByRole("row", { name: "Solar" })).toContainText("100%");
      await expect(modal.getByRole("row", { name: "Solar" })).toContainText("1.0 kWh");
      await expect(modal.getByRole("row", { name: "Battery" })).toHaveCount(0);
      await expect(modal.getByRole("row", { name: "Grid" })).toHaveCount(0);
      await expect(modal.getByRole("columnheader", { name: "Cost" })).toHaveCount(0);
    });

    test("battery leads without solar", async ({ page }) => {
      await page.goto("/#/energy?year=2026&month=9&day=18");
      await page
        .getByRole("region", { name: "Charging" })
        .getByRole("button", { name: "Sources" })
        .click();
      const modal = page.getByTestId("energy-sources-modal");
      await expectModalVisible(modal);
      await expect(modal.getByRole("row", { name: "Battery" })).toContainText("100%");
      await expect(modal.getByRole("row", { name: "Solar" })).toHaveCount(0);
      await expect(modal.getByRole("row", { name: "Grid" })).toHaveCount(0);
    });

    test("grid only", async ({ page }) => {
      await page.goto("/#/energy?year=2026&month=9&day=16");
      const heating = page.getByRole("region", { name: "Heating" });
      // the only heater is named beside the title
      await expect(heating.getByRole("heading")).toContainText("Heating");
      await expect(heating.getByRole("heading")).toContainText("Heat pump");
      await expect(heating.getByRole("listitem")).toHaveCount(0);
      await expect(heating.getByTestId("energy-stat-energy")).toContainText("1.0 kWh");
      await expect(heating.getByRole("button", { name: "Sources" })).toHaveCount(0);
    });
  });

  test("empty state", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=1&day=1");
    await expect(page.getByText("No energy data for this period.")).toBeVisible();
  });
});
