import { describe, expect, test } from "vite-plus/test";
import { SLOT_MS } from "@/utils/time";
import { slotAverage, summarizeSelection, sumSlots } from "./slots";

const from = Date.parse("2026-10-25T02:45:00+02:00");
const to = from + 2 * SLOT_MS;

const slot = (index: number, energy: number, returnEnergy = 0) => ({
  start: new Date(from + index * SLOT_MS).toISOString(),
  end: new Date(from + (index + 1) * SLOT_MS).toISOString(),
  energy,
  returnEnergy,
});

describe("calendar averages", () => {
  const meter = { title: "Meter", group: "meter" };

  test("counts measured zeros, skips gaps and keeps the running period in the sum only", () => {
    const data = [slot(0, 4, 2), slot(2, 0), slot(3, 8, 3)];
    const sum = summarizeSelection(
      [{ ...meter, data }],
      from,
      from + 4 * SLOT_MS,
      from + 3 * SLOT_MS
    );
    expect(sum).toMatchObject({ energy: 12, returnEnergy: 5, count: 3 });
    expect(sum.completed.count).toBe(2);
    expect(slotAverage(sum.completed)).toEqual({ energy: 2, returnEnergy: 1 });
    expect(slotAverage(sum.completed.totals.get(0))).toEqual(slotAverage(sum.completed));
  });

  test("counts distinct periods per device and across the stack", () => {
    const series = [
      { ...meter, paletteIndex: 2, data: [slot(0, 1)] },
      { ...meter, paletteIndex: 2, data: [slot(0, 3), slot(1, 2)] },
      { ...meter, paletteIndex: 4, data: [slot(1, 8)] },
    ];
    const { completed } = summarizeSelection(series, from, to, to);
    expect(slotAverage(completed.totals.get(2))?.energy).toBe(3);
    expect(slotAverage(completed.totals.get(4))?.energy).toBe(8);
    expect(slotAverage(completed)?.energy).toBe(7);
    expect(slotAverage(summarizeSelection(series, from, to, to, 4).completed)?.energy).toBe(8);
  });

  test("no average before the first completed period", () => {
    const sum = summarizeSelection([{ ...meter, data: [slot(0, 5)] }], from, to, from);
    expect(sum.energy).toBe(5);
    expect(slotAverage(sum.completed)).toBeUndefined();
    expect(slotAverage(sum.completed.totals.get(0))).toBeUndefined();
  });
});

describe("selected quarters", () => {
  test("includes both sides of a clock change, excludes adjacent slots", () => {
    const data = [slot(-1, 1), slot(0, 2), slot(1, 3), slot(2, 4)];
    const totals = sumSlots([{ title: "PV", group: "pv", data }], from, to);
    expect(totals.energy).toBe(5);
    expect(totals.minCount).toBe(2);
  });

  test("merges split rows and respects the focused device", () => {
    const home = { title: "Home", group: "meter", paletteIndex: 2 };
    const series = [
      { ...home, data: [slot(0, 1), slot(1, 0)] },
      { ...home, data: [slot(0, 0), slot(1, 2, 3)] },
      { ...home, paletteIndex: 4, data: [slot(0, 10)] },
    ];
    const sum = sumSlots(series, from, to, 2);
    expect(sum.totals.size).toBe(1);
    expect(sum.totals.get(2)).toMatchObject({ energy: 3, returnEnergy: 3 });
    expect(sum.minCount).toBe(2);
    expect(sumSlots(series, from, to, 4).minCount).toBe(1);
    expect(sumSlots(series, from, to).minCount).toBe(1);
  });

  test("checks coverage per entity, combining split rows", () => {
    const home = { title: "Home", group: "meter", paletteIndex: 0 };
    const above = { ...home, data: [slot(0, 1)] };
    const below = { ...home, data: [slot(1, 2)] };
    expect(sumSlots([above, below], from, to).minCount).toBe(2);
    const other = { ...below, paletteIndex: 1 };
    expect(sumSlots([above, other], from, to).minCount).toBe(1);
    const empty = sumSlots([above, { ...other, data: [] }], from, to);
    expect(empty.minCount).toBe(0);
    expect(empty.totals.has(1)).toBe(false);
  });

  test("weights costs by priced energy in each direction", () => {
    const grid = { title: "Grid", group: "grid" };
    const data = [
      { ...slot(0, 2, 1), cost: 0.2, pricedEnergy: 2, returnCost: 0, pricedReturnEnergy: 1 },
      { ...slot(1, 1, 3), cost: 0.4, pricedEnergy: 1, returnCost: 0.4, pricedReturnEnergy: 3 },
      slot(2, 1, 1),
    ];
    const sum = sumSlots([{ ...grid, data }], from, to + SLOT_MS);
    expect(sum.energy).toBe(4);
    expect(sum.partialCost).toBe(true);
    expect(sum.price).toBeCloseTo(0.2);
    expect(sum.returnPrice).toBeCloseTo(0.1);
    const unpriced = sumSlots([{ ...grid, data }], to, to + SLOT_MS);
    expect(unpriced.cost).toBeUndefined();
    expect(unpriced.price).toBeUndefined();
  });
});
