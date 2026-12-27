import { describe, expect, test } from "vite-plus/test";
import { productionCost, productionSplit } from "./overview";
import type { Flow, FlowSink, FlowSource } from "./types";

// A bucket of the chart (a slot, day or month), described by what happened in
// it: kWh per "source>sink". Its metered production follows from that.
const bucket = (energy: Record<string, number>) => {
  const flows = Object.entries(energy).map(([key, energy]): Flow => {
    const [from, to] = key.split(">") as [FlowSource, FlowSink];
    return { from, to, energy };
  });
  const pv = flows.filter((f) => f.from === "pv").reduce((acc, f) => acc + f.energy, 0);
  return { pv, flows };
};

const sunnyDay = { "pv>home": 6, "pv>battery": 2, "pv>export": 2 };
// the battery is charged from the grid at night, the little sun goes to the house
const gridChargeDay = { "grid>battery": 9, "grid>home": 5, "pv>home": 1 };
const bothDays = {
  "pv>home": 7,
  "pv>battery": 2,
  "pv>export": 2,
  "grid>battery": 9,
  "grid>home": 5,
};

describe("productionSplit", () => {
  test("production is used directly, stored or exported", () => {
    const split = productionSplit(
      bucket({ "pv>home": 4, "pv>loadpoint": 1, "pv>battery": 2, "pv>export": 3 })
    );
    expect(split).toEqual({ directUse: 5, batteryCharge: 2, export: 3 });
  });

  test("battery charged from the grid is no solar battery charge", () => {
    const split = productionSplit(bucket(gridChargeDay));
    expect(split).toEqual({ directUse: 1, batteryCharge: 0, export: 0 });
  });

  test("grid charging at night leaves the direct use of the day alone", () => {
    const split = productionSplit(
      bucket({ "grid>battery": 6, "pv>home": 5, "pv>battery": 2, "pv>export": 3 })
    );
    expect(split).toEqual({ directUse: 5, batteryCharge: 2, export: 3 });
  });

  test("a month shows what its days add up to", () => {
    const days = [sunnyDay, gridChargeDay].map((day) => productionSplit(bucket(day)));
    const month = productionSplit(bucket(bothDays));
    expect(month).toEqual({
      directUse: days[0]!.directUse + days[1]!.directUse,
      batteryCharge: days[0]!.batteryCharge + days[1]!.batteryCharge,
      export: days[0]!.export + days[1]!.export,
    });
    expect(month).toEqual({ directUse: 7, batteryCharge: 2, export: 2 });
  });

  test("energy the battery exports is no solar export", () => {
    const split = productionSplit(bucket({ "battery>export": 2, "pv>home": 10 }));
    expect(split).toEqual({ directUse: 10, batteryCharge: 0, export: 0 });
  });

  test("production the attribution could not place counts as direct use", () => {
    const split = productionSplit({ ...bucket({ "pv>home": 7, "pv>export": 3 }), pv: 10.5 });
    expect(split).toEqual({ directUse: 7.5, batteryCharge: 0, export: 3 });
  });
});

describe("productionCost", () => {
  test("prices the same bands as the energy split", () => {
    const flows = [
      { from: "pv" as const, to: "home" as const, energy: 4, cost: 0.4 },
      { from: "pv" as const, to: "loadpoint" as const, energy: 1, cost: 0.1 },
      { from: "pv" as const, to: "battery" as const, energy: 2, cost: 0.2 },
      { from: "pv" as const, to: "export" as const, energy: 3, cost: 0.3 },
    ];
    expect(productionCost({ pv: 10, flows })).toEqual({
      directUse: 0.5,
      batteryCharge: 0.2,
      export: 0.3,
    });
  });

  test("unplaced production stays unpriced", () => {
    const flows = [
      { from: "pv" as const, to: "home" as const, energy: 7, cost: 0.7 },
      { from: "pv" as const, to: "export" as const, energy: 3, cost: 0.3 },
    ];
    expect(productionCost({ pv: 10.5, flows })).toEqual({
      directUse: 0.7,
      batteryCharge: 0,
      export: 0.3,
    });
  });
});
