import { test, expect } from "@playwright/test";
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
          { from: "pv", to: "home", energy: 1, ...priced(0.1, 1) },
          { from: "pv", to: "battery", energy: 1, ...priced(0.1, 1) },
          { from: "pv", to: "loadpoint", energy: 1, ...priced(0.1, 1) },
          { from: "pv", to: "export", energy: 1, ...priced(0.1, 1) },
          { from: "battery", to: "home", energy: 1, ...priced(0.11, 1) },
          { from: "grid", to: "loadpoint", energy: 2, ...priced(0.6, 2) },
        ],
        entities: [
          {
            group: "loadpoint",
            title: "Carport",
            flows: [
              { from: "pv", to: "loadpoint", energy: 1, ...priced(0.1, 1), pvEnergy: 1 },
              { from: "grid", to: "loadpoint", energy: 2, ...priced(0.6, 2) },
            ],
          },
          {
            group: "consumer",
            title: "",
            virtual: true,
            flows: [
              { from: "pv", to: "home", energy: 1, ...priced(0.1, 1), pvEnergy: 1 },
              { from: "battery", to: "home", energy: 1, ...priced(0.11, 1), pvEnergy: 1 },
            ],
          },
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

    // currency mode: money first, energy as the subline, bars as amounts
    await page.getByTitle("Currency", { exact: true }).click();
    const gridImport = grid.getByTestId("energy-stat-gridImport");
    const gridExport = grid.getByTestId("energy-stat-gridExport");
    await expect(gridImport).toHaveText(/0\.60 €.*2\.0 kWh/);
    await expect(gridExport).toHaveText(/-\s*0\.10 €.*1\.0 kWh/);
    await expect(
      grid.getByRole("listitem").filter({ hasText: "Export" }).filter({ hasNotText: "price" })
    ).toContainText(/-\s*0\.10 €/);
    const moneyChart = grid.getByTestId("group-chart-grid");
    const moneyBox = await moneyChart.boundingBox();
    if (!moneyBox) throw new Error("chart not visible");
    await moneyChart.hover({
      position: { x: 36 + ((moneyBox.width - 72) * 48.5) / 96, y: moneyBox.height / 2 },
    });
    const exportRow = page
      .getByRole("table")
      .getByRole("row", { name: /Exported/ })
      .filter({ hasNotText: "Price" });
    await expect(exportRow).toContainText("€");
    await expect(exportRow).toContainText("-");
    await expect(exportRow).not.toContainText("kWh");
    await page.getByTitle("Energy", { exact: true }).click();
    await expect(gridImport).toHaveText(/2\.0 kWh.*0\.60 €/);
    await expect(gridExport).toHaveText(/1\.0 kWh.*0\.10 €/);

    const overview = page.getByRole("region", { name: "Overview" });
    await overview.getByTitle("Overview", { exact: true }).click();
    await page.getByTitle("Currency", { exact: true }).click();
    const overviewChart = overview.getByTestId("group-chart-meter");
    const overviewBox = await overviewChart.boundingBox();
    if (!overviewBox) throw new Error("chart not visible");
    await overviewChart.hover({
      position: { x: 36 + ((overviewBox.width - 72) * 48.5) / 96, y: overviewBox.height / 2 },
    });
    const overviewTooltip = page.getByRole("table");
    await expect(overviewTooltip).toContainText("€");
    await expect(overviewTooltip).not.toContainText("kWh");
    await expect(
      overviewTooltip.getByRole("row", { name: /Grid export/ }).filter({ hasNotText: "Price" })
    ).toContainText("-");
    await expect(overview.getByRole("listitem").filter({ hasText: "Grid export" })).toContainText(
      "-"
    );
    const overviewRows = await overviewTooltip.getByRole("row").allTextContents();
    const chargeAt = overviewRows.findIndex((row) => row.includes("Battery charge"));
    const directAt = overviewRows.findIndex((row) => row.includes("Direct use"));
    const exportAt = overviewRows.findIndex((row) => row.includes("Grid export"));
    expect(chargeAt).toBeGreaterThan(-1);
    expect(directAt).toBeGreaterThan(chargeAt);
    expect(exportAt).toBeGreaterThan(directAt);
    await page.getByTitle("Energy", { exact: true }).click();

    const productionCard = page.getByRole("region", { name: "Production" });
    await page.getByTitle("Currency", { exact: true }).click();
    const productionMoney = productionCard.getByTestId("group-chart-pv");
    const productionMoneyBox = await productionMoney.boundingBox();
    if (!productionMoneyBox) throw new Error("chart not visible");
    await productionMoney.hover({
      position: { x: slotX(productionMoneyBox.width, 48), y: productionMoneyBox.height / 2 },
    });
    await expect(page.getByRole("table")).toContainText("€");
    await expect(page.getByRole("table")).not.toContainText("kWh");
    await page.getByTitle("Energy", { exact: true }).click();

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

  test("production tooltip with forecast", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=9&day=15");
    // 12:00: 2 kWh produced, 1.6 kWh forecast, as average power
    const chart = page.getByRole("region", { name: "Production" }).getByTestId("group-chart-pv");
    const box = await chart.boundingBox();
    if (!box) throw new Error("chart not visible");
    await chart.hover({ position: { x: slotX(box.width, 48), y: box.height / 2 } });
    const tooltip = page.getByRole("table");
    await expect(tooltip).toContainText("12:00 – 12:15");
    await expect(
      tooltip.getByRole("row", { name: "Production 2.0 kWh 8.0 kW", exact: true })
    ).toBeVisible();
    await expect(
      tooltip.getByRole("row", { name: "Forecast 1.6 kWh 6.4 kW", exact: true })
    ).toBeVisible();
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
      // the first move can land before the chart shows its tooltip
      await chart.hover({ position: { x, y: y + 1 } });
      await expect(tooltip.getByRole("row", { name: "Charged 500 Wh", exact: true })).toBeVisible();
      await expect(
        tooltip.getByRole("row", { name: "Discharged 0 Wh", exact: true })
      ).toBeVisible();
      await expect(tooltip.getByRole("row", { name: "Charge 50%", exact: true })).toBeVisible();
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
    await expect(tooltip.getByRole("row", { name: /Imported Amount/ })).toContainText("0.60 €");
    await expect(tooltip.getByRole("row", { name: /Exported Amount/ })).toContainText("0.10 €");
    await expect(tooltip.getByRole("row", { name: /Imported.*Price/ })).toContainText(
      "30.0 ct/kWh"
    );
    await expect(tooltip.getByRole("row", { name: /Exported.*Price/ })).toContainText(
      "10.0 ct/kWh"
    );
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

      // heat pump 1 kWh at 0.30, bars as amounts
      await page.getByTitle("Currency", { exact: true }).click();
      await expect(heating.getByTestId("energy-stat-energy")).toContainText("0.30 €");
      const heatingChart = heating.getByTestId("group-chart-loadpoint");
      const heatingBox = await heatingChart.boundingBox();
      if (!heatingBox) throw new Error("chart not visible");
      await heatingChart.hover({
        position: { x: slotX(heatingBox.width, 48), y: heatingBox.height / 2 },
      });
      await expect(page.getByRole("table")).toContainText("€");
      await expect(page.getByRole("table")).not.toContainText("kWh");
      await page.getByTitle("Energy", { exact: true }).click();
    });
  });

  test("empty state", async ({ page }) => {
    await page.goto("/#/energy?year=2026&month=1&day=1");
    await expect(page.getByText("No energy data for this period.")).toBeVisible();
  });
});
