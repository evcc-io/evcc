import { describe, expect, test } from "vite-plus/test";
import { attachCosts } from "./costs";
import type { HistorySeries } from "./GroupChart.vue";
import type { FlowBucket } from "./types";

const start = "2026-09-15T12:00:00+02:00";

const series = (group: string, title: string, energy: number, returnEnergy = 0): HistorySeries => ({
  title,
  group,
  data: [{ start, end: start, energy, returnEnergy }],
});

describe("attachCosts", () => {
  const buckets: FlowBucket[] = [
    {
      start,
      flows: [
        { from: "pv", to: "home", energy: 1, cost: 0.1, pricedEnergy: 1 },
        { from: "pv", to: "loadpoint", energy: 1, cost: 0.1, pricedEnergy: 1 },
        { from: "pv", to: "battery", energy: 1, cost: 0.1, pricedEnergy: 1 },
        { from: "pv", to: "export", energy: 1, cost: 0.1, pricedEnergy: 1 },
        { from: "battery", to: "home", energy: 1, cost: 0.11, pricedEnergy: 1 },
      ],
      entities: [
        {
          group: "loadpoint",
          title: "Carport",
          flows: [{ from: "pv", to: "loadpoint", energy: 1, cost: 0.1, pricedEnergy: 1 }],
        },
      ],
    },
  ];

  test("prices production, battery and the loadpoint from the bucket", () => {
    const priced = attachCosts(
      [
        series("pv", "Roof", 4),
        series("battery", "Battery", 1, 1),
        series("loadpoint", "Carport", 3),
        series("grid", "Grid", 2, 1),
      ],
      buckets
    );
    expect(priced[0]?.data[0]?.cost).toBeCloseTo(0.4);
    expect(priced[1]?.data[0]?.cost).toBeCloseTo(0.1);
    expect(priced[1]?.data[0]?.returnCost).toBeCloseTo(0.11);
    expect(priced[2]?.data[0]?.cost).toBeCloseTo(0.1);
    expect(priced[3]?.data[0]?.cost).toBeUndefined();
  });

  test("leaves unpriced slots without a cost", () => {
    const priced = attachCosts(
      [series("pv", "Roof", 4), series("loadpoint", "Carport", 3)],
      [
        {
          start,
          flows: [{ from: "pv", to: "loadpoint", energy: 1 }],
          entities: [
            {
              group: "loadpoint",
              title: "Carport",
              flows: [{ from: "pv", to: "loadpoint", energy: 1 }],
            },
          ],
        },
      ]
    );
    expect(priced[0]?.data[0]?.cost).toBeUndefined();
    expect(priced[1]?.data[0]?.cost).toBeUndefined();
  });
});
