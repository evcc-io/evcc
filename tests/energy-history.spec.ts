import { test, expect, type Page, type Locator } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import { expectModalVisible, expectModalHidden } from "./utils";

test.use({ baseURL: baseUrl() });

const from = "2026-03-24T21:00:00+01:00";
const to = "2026-03-25T01:00:00+01:00";

test.beforeAll(async () => {
  await start(undefined, "energy-history.sql");
});
test.afterAll(async () => {
  await stop();
});

test.describe("api", () => {
  test("15-minute resolution", async ({ request }) => {
    const res = await request.get(`${baseUrl()}/api/history/energy`, {
      params: { from, to },
    });
    expect(res.ok()).toBeTruthy();

    const data = await res.json();
    expect(data).toHaveLength(2);

    const grid = data.find((s: { title: string }) => s.title === "grid");
    const home = data.find((s: { title: string }) => s.title === "home");
    expect(grid).toBeDefined();
    expect(home).toBeDefined();

    expect(grid.data).toHaveLength(6);
    expect(home.data).toHaveLength(6);

    expect(home.data[0].energy).toBeCloseTo(0.1, 4);
    expect(home.data[0].returnEnergy).toBeCloseTo(0, 4);
    expect(grid.data[0].energy).toBeCloseTo(0.5, 4);
    expect(grid.data[0].returnEnergy).toBeCloseTo(0.1, 4);
  });

  test("day aggregation", async ({ request }) => {
    const res = await request.get(`${baseUrl()}/api/history/energy`, {
      params: { from, to, aggregate: "day" },
    });
    expect(res.ok()).toBeTruthy();

    const data = await res.json();
    expect(data).toHaveLength(2);

    const grid = data.find((s: { title: string }) => s.title === "grid");
    const home = data.find((s: { title: string }) => s.title === "home");
    expect(grid).toBeDefined();
    expect(home).toBeDefined();

    expect(grid.data).toHaveLength(2);
    expect(home.data).toHaveLength(2);

    const [homeDay1, homeDay2] = home.data;
    const [gridDay1, gridDay2] = grid.data;

    // day 1 (2026-03-24): 4 slots
    expect(homeDay1.energy).toBeCloseTo(0.4, 4);
    expect(homeDay1.returnEnergy).toBeCloseTo(0, 4);
    expect(gridDay1.energy).toBeCloseTo(2.0, 4);
    expect(gridDay1.returnEnergy).toBeCloseTo(0.4, 4);

    // day 2 (2026-03-25): 2 slots
    expect(homeDay2.energy).toBeCloseTo(0.2, 4);
    expect(homeDay2.returnEnergy).toBeCloseTo(0, 4);
    expect(gridDay2.energy).toBeCloseTo(1.0, 4);
    expect(gridDay2.returnEnergy).toBeCloseTo(0.2, 4);
  });
});

// the period's data is shown, a day without sources has no overview to wait for
async function loaded(page: Page): Promise<void> {
  await expect(page.locator('main [aria-busy="false"]')).toBeVisible();
}

async function gotoDay(page: Page, year: number, month: number, day: number): Promise<void> {
  await page.goto(`/#/energy?period=day&year=${year}&month=${month}&day=${day}`);
  await loaded(page);
}

async function gotoMonth(page: Page, year: number, month: number): Promise<void> {
  await page.goto(`/#/energy?period=month&year=${year}&month=${month}`);
  await loaded(page);
}

const CARDS: Record<string, string> = {
  pv: "Production",
  battery: "Battery",
  consumer: "Consumption",
  meter: "Additional meters",
};

// the share of one source in the breakdown behind a sources button
async function expectSource(page: Page, sources: Locator, source: string, share: string) {
  await sources.click();
  const modal = page.getByTestId("energy-sources-modal");
  await expectModalVisible(modal);
  await expect(modal.getByRole("row", { name: source })).toContainText(share);
  await modal.getByRole("button", { name: "Close" }).click();
  await expectModalHidden(modal);
}

function card(page: Page, group: string): Locator {
  return page.getByRole("region", { name: CARDS[group] ?? "" });
}

function chart(page: Page, group: string): Locator {
  return card(page, group).getByTestId(`group-chart-${group}`).first();
}

// Y-axis labels rendered by echarts: position=right uses text-anchor=start.
// DOM order: axis name first, then ticks bottom→top (min, ..., max). The rotated
// lower side label shares the anchor
async function yAxis(c: Locator): Promise<string[]> {
  const els = c.locator('svg text[text-anchor="start"]');
  await els.first().waitFor();
  return (await els.allTextContents()).filter((t) => t !== "Discharge");
}

test.describe("axis and units", () => {
  test("battery ±3 kW, 1 decimal", async ({ page }) => {
    await gotoDay(page, 2026, 4, 3);
    // discharge below the baseline is positive power
    expect(await yAxis(chart(page, "battery"))).toEqual([
      "kW",
      "3.0",
      "1.5",
      "0.0",
      "-1.5",
      "-3.0",
    ]);
  });

  test("battery ±6 kW, integer labels", async ({ page }) => {
    await gotoDay(page, 2026, 4, 4);
    expect(await yAxis(chart(page, "battery"))).toEqual(["kW", "6", "3", "0", "-3", "-6"]);
  });

  test("unidirectional axis stays positive", async ({ page }) => {
    await gotoDay(page, 2026, 4, 5);
    // Unidirectional groups use echarts auto-scale (min: 0). Peak 1.6 kW → ticks 0..2.
    expect(await yAxis(chart(page, "pv"))).toEqual(["kW", "0.0", "0.5", "1.0", "1.5", "2.0"]);
  });

  test("stacked entities + overlay not clipped", async ({ page }) => {
    await gotoDay(page, 2026, 5, 2);
    // Stacked east+west peak = 1.8 kWh × 4 = 7.2 kW → niceCeil = 8.
    expect(await yAxis(chart(page, "pv"))).toEqual(["kW", "0", "2", "4", "6", "8"]);
  });

  test("month view uses kWh unit", async ({ page }) => {
    await gotoMonth(page, 2026, 6);
    // energy amounts, unsigned
    expect(await yAxis(chart(page, "battery"))).toEqual(["kWh", "2.0", "1.0", "0.0", "1.0", "2.0"]);
  });
});

test.describe("production card", () => {
  // 2026-05-02 12:00: PV East 4 kW below, PV West 3.2 kW on top
  test("day bar segment focuses its entity, its bar shows all again", async ({ page }) => {
    await gotoDay(page, 2026, 5, 2);
    const production = card(page, "pv");
    const bars = chart(page, "pv");
    const box = await bars.boundingBox();
    if (!box) throw new Error("chart not visible");
    const position = { x: 36 + ((box.width - 72) * 48.5) / 96, y: 36 + (box.height - 56) * 0.75 };

    await bars.click({ position });
    await expect(production.getByRole("heading", { name: "PV East" })).toBeVisible();
    await bars.click({ position });
    await expect(production.getByRole("heading", { name: "Production" })).toBeVisible();
  });
});

test.describe("consumption breakdown", () => {
  // 2026-04-07: home = 1.0 kWh, Kitchen = 0.4 kWh, Office = 0.3 kWh,
  // virtual Others = home − meters = 0.3 kWh.
  test("home total, bars, tiles, virtual Others", async ({ page }) => {
    await gotoDay(page, 2026, 4, 7);
    const consumption = card(page, "consumer");
    await expect(consumption).toBeVisible();

    // Card total = home, not sum of meters.
    await expect(consumption.getByTestId("energy-stat-energy")).toContainText("1.0 kWh");

    // Others (virtual) + explicit meters stacked over time, a legend row each
    const names = ["Others 300 Wh", "Kitchen 400 Wh", "Office 300 Wh"];
    await expect(consumption.getByRole("heading", { name: "Consumption" })).toBeVisible();
    await expect(chart(page, "consumer")).toBeVisible();
    for (const name of names) {
      await expect(consumption.getByRole("button", { name })).toHaveCount(1);
    }

    // their shares of the day: a tile each on top of the legend
    await consumption.getByTitle("Treemap").click();
    await expect(chart(page, "consumer")).toHaveCount(0);
    for (const name of names) {
      await expect(consumption.getByRole("button", { name })).toHaveCount(2);
    }
  });

  test("bars or treemap, remembered", async ({ page }) => {
    await gotoDay(page, 2026, 4, 7);
    const consumption = card(page, "consumer");
    const treemap = consumption.getByTestId("entity-treemap");
    await expect(chart(page, "consumer")).toBeVisible();
    await expect(treemap).toHaveCount(0);

    // the tiles replace the bars, the legend stays
    await consumption.getByTitle("Treemap").click();
    await expect(treemap).toContainText("Kitchen");

    await page.reload();
    await expect(treemap).toContainText("Kitchen");

    // a selected consumer takes the card over, the crumb leads back to the view
    await consumption.getByRole("button", { name: "Kitchen 400 Wh" }).first().click();
    await expect(page.getByTestId("consumer-detail")).toBeVisible();
    await expect(consumption.getByTitle("Treemap")).toHaveCount(0);
    await expect(consumption.getByTitle("Pattern")).toBeVisible();
    await expect(treemap).toHaveCount(0);
    await consumption.getByRole("button", { name: "Consumption" }).click();
    await expect(page.getByTestId("consumer-detail")).toHaveCount(0);
    await expect(treemap).toBeVisible();
  });

  // 2026-03-24: home = 0.4 kWh, no meter entities with data.
  test("home without meters shows the consumption alone", async ({ page }) => {
    await gotoDay(page, 2026, 3, 24);
    const consumption = card(page, "consumer");
    await expect(consumption.getByRole("heading", { name: "Consumption" })).toBeVisible();
    await expect(consumption.getByTestId("energy-stat-energy")).toContainText("400 Wh");
    await expect(chart(page, "consumer")).toBeVisible();
    // nothing to break down: no tiles, no legend, not closable
    await expect(consumption.getByRole("button", { name: "Others" })).toHaveCount(0);
    await expect(consumption.getByRole("button", { name: "Close" })).toHaveCount(0);
    await expect(consumption.getByTitle("Treemap")).toHaveCount(0);
  });

  // 2026-04-12: consumers are not a bidirectional group. Return energy is
  // ignored, not netted or split: home 1.0, Kitchen 0.4.
  test("return energy is ignored", async ({ page }) => {
    await gotoDay(page, 2026, 4, 12);
    const consumption = card(page, "consumer");
    await expect(consumption.getByTestId("energy-stat-energy")).toContainText("1.0 kWh");
    await expect(consumption.getByRole("button", { name: "Kitchen 400 Wh" }).first()).toBeVisible();
    await expect(consumption.getByRole("button", { name: "Others 600 Wh" }).first()).toBeVisible();
  });

  test("legend row opens the detail with its own axis, second click closes", async ({ page }) => {
    await gotoDay(page, 2026, 4, 7);
    const consumption = card(page, "consumer");
    const kitchen = consumption.getByRole("button", { name: "Kitchen 400 Wh" }).first();
    await kitchen.click();

    // Kitchen alone: peak 400 W → unit switches to W, floored at 1000 W.
    const detail = page.getByTestId("consumer-detail");
    await expect(detail).toBeVisible();
    await expect
      .poll(() => yAxis(chart(page, "consumer")))
      .toEqual(["W", "0", "250", "500", "750", "1,000"]);

    // the house ran on solar that hour, the consumer inherits its sources
    const sources = detail.getByRole("button", { name: "Sources" });
    await expectSource(page, sources, "Solar", "100%");
    await sources.click();
    const modal = page.getByTestId("energy-sources-modal");
    await expectModalVisible(modal);
    await expect(modal.getByRole("heading", { name: "Kitchen" })).toBeVisible();
    await expect(modal.getByRole("row", { name: "Solar" })).toContainText("400 Wh");
    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);

    await kitchen.click();
    await expect(detail).toHaveCount(0);
  });

  test("consumers priced by their own slots", async ({ page }) => {
    await gotoDay(page, 2026, 4, 14);
    const consumption = card(page, "consumer");
    await expect(consumption).toContainText("1.6 kWh");
    await expect(consumption).toContainText("0.32 €");
    await expect(consumption).toContainText("ø 20.0 ct");

    // legend rows: each at its own price, not the house average
    const kitchen = consumption.getByRole("button", { name: "Kitchen 400 Wh 0.04 €" });
    const office = consumption.getByRole("button", { name: "Office 400 Wh 0.12 €" });
    const others = consumption.getByRole("button", { name: "Others 800 Wh 0.16 €" });
    await expect(kitchen).toBeVisible();
    await expect(office).toBeVisible();
    await expect(others).toBeVisible();

    const detail = page.getByTestId("consumer-detail");
    await kitchen.click();
    await expect(detail.getByRole("heading", { name: "Kitchen" })).toBeVisible();
    await expect(detail).toContainText("0.04 €");
    await expect(detail).toContainText("ø 10.0 ct");
    await expectSource(page, detail.getByRole("button", { name: "Sources" }), "Solar", "100%");

    await office.click();
    await expect(detail.getByRole("heading", { name: "Office" })).toBeVisible();
    await expect(detail).toContainText("0.12 €");
    await expect(detail).toContainText("ø 30.0 ct");
    await expectSource(page, detail.getByRole("button", { name: "Sources" }), "Grid", "100%");

    await others.click();
    await expect(detail.getByRole("heading", { name: "Others" })).toBeVisible();
    await expect(detail).toContainText("ø 20.0 ct");
    await expectSource(page, detail.getByRole("button", { name: "Sources" }), "Solar", "50%");
  });
  test("day bar segment opens its consumer, its bar closes", async ({ page }) => {
    await gotoDay(page, 2026, 4, 7);
    const bars = chart(page, "consumer");
    const box = await bars.boundingBox();
    if (!box) throw new Error("chart not visible");
    // 12:15, half way up the stack: Office below, Kitchen in the middle, Others on top
    await bars.click({
      position: { x: 36 + ((box.width - 72) * 49.5) / 96, y: 36 + (box.height - 56) / 2 },
    });
    const detail = page.getByTestId("consumer-detail");
    await expect(detail.getByRole("heading", { name: "Kitchen" })).toBeVisible();

    // alone Kitchen fills the lower 400 W of a 1000 W axis
    await chart(page, "consumer").click({
      position: { x: 36 + ((box.width - 72) * 49.5) / 96, y: 36 + (box.height - 56) * 0.8 },
    });
    await expect(detail).toHaveCount(0);
  });
});

test.describe("charging card", () => {
  // 2026-04-15: Carport 0.4 kWh, Garage 0.2 kWh
  test("several loadpoints: treemap, pattern for a focused one", async ({ page }) => {
    await gotoDay(page, 2026, 4, 15);
    const charging = page.getByRole("region", { name: "Charging" });
    await expect(charging.getByTitle("Pattern")).toHaveCount(0);

    await charging.getByTitle("Treemap").click();
    const treemap = charging.getByTestId("entity-treemap");
    await expect(treemap).toContainText("Carport");
    await expect(treemap).toContainText("Garage");

    // a tile focuses its loadpoint, one color: the pattern takes the treemap's place
    await treemap.getByRole("button", { name: "Carport" }).click();
    await expect(charging.getByRole("heading", { name: "Carport" })).toBeVisible();
    await expect(charging.getByTestId("energy-stat-energy")).toContainText("400 Wh");
    await expect(treemap).toHaveCount(0);
    await expect(charging.getByTitle("Treemap")).toHaveCount(0);
    await expect(charging.getByTitle("Pattern")).toBeVisible();
  });
});

test.describe("battery card", () => {
  // 2026-07: Battery 6.0/3.0 kWh, Battery 2 balanced at 4.5/4.5 kWh. A net sum
  // would collapse the balanced battery to zero, so both directions are shown.
  test("month keeps charge and discharge apart per battery", async ({ page }) => {
    await gotoMonth(page, 2026, 7);
    // one card, a legend row per battery and the sums in the header
    const battery = page.getByRole("region", { name: "Battery" });
    await expect(battery).toHaveCount(1);
    await expect(battery.getByRole("button", { name: "Battery 6.0 kWh 3.0 kWh" })).toBeVisible();
    const second = battery.getByRole("button", { name: "Battery 2 4.5 kWh 4.5 kWh" });
    await expect(second).toBeVisible();
    await expect(battery.getByTestId("energy-stat-charged")).toContainText("10.5 kWh");
    await expect(battery.getByTestId("energy-stat-discharged")).toContainText("7.5 kWh");

    // a row focuses its battery, the header follows
    await second.click();
    await expect(battery.getByTestId("energy-stat-charged")).toContainText("4.5 kWh");
    await second.click();
    await expect(battery.getByTestId("energy-stat-charged")).toContainText("10.5 kWh");
  });
});

test.describe("additional meters", () => {
  // 2026-04-09: single ext meter "Submeter" = 1.2 kWh, no home data.
  test("standalone card without virtual Others", async ({ page }) => {
    await gotoDay(page, 2026, 4, 9);
    const additional = card(page, "meter");
    await expect(additional).toBeVisible();
    await expect(additional).toContainText("Submeter");
    await expect(additional).toContainText("1.2 kWh");
    await expect(additional.getByText("Others", { exact: true })).toBeHidden();
    // neither grid, production nor battery: no overview
    await expect(page.getByRole("region", { name: "Overview" })).toHaveCount(0);
  });

  // 2026-04-10: same meter with export. Negatives flip the axis to symmetric.
  test("bidirectional axis when data contains exports", async ({ page }) => {
    await gotoDay(page, 2026, 4, 10);
    expect(await yAxis(chart(page, "meter"))).toEqual(["kW", "-2.0", "-1.0", "0.0", "1.0", "2.0"]);
  });

  // 2026-04-10: "Submeter" 2.0/0.4 kWh, both directions as stats.
  test("bidirectional meter shows both directions", async ({ page }) => {
    await gotoDay(page, 2026, 4, 10);
    const additional = card(page, "meter");
    await expect(additional).toContainText("Energy2.0 kWh");
    await expect(additional).toContainText("Energy (reverse)400 Wh");
  });

  // 2026-04-13: export-only meter. Return energy alone shows the reverse stat.
  test("export-only meter shows the reverse direction", async ({ page }) => {
    await gotoDay(page, 2026, 4, 13);
    const additional = card(page, "meter");
    await expect(additional).toContainText("Feed-in meter");
    await expect(additional).toContainText("Energy (reverse)1.2 kWh");
  });
});

test.describe("reconnect", () => {
  test("page still shows content after backend restart", async ({ page }) => {
    await gotoDay(page, 2026, 3, 24);
    await restart();
    await expect(page.getByRole("region", { name: "Overview" })).toBeVisible();
  });
});
