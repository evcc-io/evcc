import { afterEach, beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { computed, reactive } from "vue";
import type { Forecast } from "@/types/evcc";
import {
  adjustedSolar,
  expandForecast,
  findLowestSumSlotIndex,
  isStaticTariff,
  withSolarDetails,
} from "./forecast";

describe("expandForecast", () => {
  test("expands slots to milliseconds", () => {
    expect(expandForecast({ grid: [[1735689600, 1735693200, 0.25]] }).grid).toEqual([
      { start: 1735689600000, end: 1735693200000, value: 0.25 },
    ]);
  });

  test("keeps the estimate marker", () => {
    expect(expandForecast({ grid: [[1735689600, 1735693200, 0.25, 1]] }).grid).toEqual([
      { start: 1735689600000, end: 1735693200000, value: 0.25, estimate: true },
    ]);
  });

  test("expands the solar timeseries", () => {
    expect(expandForecast({ solar: [[1735689600, 1000]] }).solar).toEqual({
      timeseries: [{ ts: 1735689600000, val: 1000 }],
    });
  });

  test("handles missing input", () => {
    expect(expandForecast(undefined)).toEqual({
      grid: undefined,
      co2: undefined,
      solar: undefined,
      planner: undefined,
      feedin: undefined,
      temperature: undefined,
    });
  });
});

describe("withSolarDetails", () => {
  const today = { energy: 1000, complete: true };

  test("merges details and keeps the expanded series", () => {
    const fc = expandForecast({ solar: [[1735689600, 100]] });
    const res = withSolarDetails(fc, { scale: 1, today });
    expect(res.solar).toEqual({ scale: 1, today, timeseries: [{ ts: 1735689600000, val: 100 }] });
    expect(res.solar?.timeseries).toBe(fc.solar?.timeseries);
  });

  test("details updates do not expand the series again", () => {
    const state = reactive<{ forecast: Forecast }>({
      forecast: { solar: [[1735689600, 100]], solarDetails: { today } },
    });
    let expanded = 0;
    const series = computed(() => {
      expanded++;
      return expandForecast(state.forecast);
    });
    const ui = computed(() => withSolarDetails(series.value, state.forecast.solarDetails));

    expect(ui.value.solar?.today?.energy).toBe(1000);
    state.forecast.solarDetails = { today: { energy: 2, complete: true } }; // shard update
    expect(ui.value.solar?.today?.energy).toBe(2);
    expect(expanded).toBe(1);
  });

  test("keeps the forecast without solar", () => {
    const fc = expandForecast({});
    expect(withSolarDetails(fc, undefined)).toBe(fc);
  });
});

describe("findLowestSumSlotIndex", () => {
  test("finds lowest sum with span of 4", () => {
    const slots = [
      { start: 1735689600000, value: 10 },
      { start: 1735690500000, value: 8 },
      { start: 1735691400000, value: 6 },
      { start: 1735692300000, value: 4 }, // sum 28 (index 0)
      { start: 1735693200000, value: 2 }, // sum 20 (index 1)
      { start: 1735694100000, value: 3 }, // sum 14 (index 2)
      { start: 1735695000000, value: 5 }, // sum 13 (index 3) lowest
      { start: 1735695900000, value: 7 }, // sum 17 (index 4)
    ];
    expect(findLowestSumSlotIndex(slots, 4)).toBe(3);
  });

  test("returns -1 when not enough slots", () => {
    const slots = [
      { start: 1735689600000, value: 10 },
      { start: 1735690500000, value: 8 },
    ];
    expect(findLowestSumSlotIndex(slots, 4)).toBe(-1);
  });

  test("handles exact span length", () => {
    const slots = [
      { start: 1735689600000, value: 5 },
      { start: 1735690500000, value: 3 },
      { start: 1735691400000, value: 2 },
      { start: 1735692300000, value: 1 },
    ];
    expect(findLowestSumSlotIndex(slots, 4)).toBe(0);
  });

  test("finds lowest at end", () => {
    const slots = [
      { start: 1735689600000, value: 10 },
      { start: 1735690500000, value: 10 },
      { start: 1735691400000, value: 1 },
      { start: 1735692300000, value: 1 },
      { start: 1735693200000, value: 1 },
    ];
    expect(findLowestSumSlotIndex(slots, 3)).toBe(2);
  });

  test("returns first index when multiple equal sums", () => {
    const slots = [
      { start: 1735689600000, value: 2 },
      { start: 1735690500000, value: 2 }, // sum 4
      { start: 1735691400000, value: 2 }, // sum 4 (same)
      { start: 1735692300000, value: 2 },
    ];
    expect(findLowestSumSlotIndex(slots, 2)).toBe(0);
  });
});

describe("isStaticTariff", () => {
  test("returns false for undefined", () => {
    expect(isStaticTariff(undefined)).toBe(false);
  });

  test("returns false for empty array", () => {
    expect(isStaticTariff([])).toBe(false);
  });

  test("returns true when all values are identical", () => {
    const slots = [
      { start: 1735689600000, end: 1735690500000, value: 0.25 },
      { start: 1735690500000, end: 1735691400000, value: 0.25 },
      { start: 1735691400000, end: 1735692300000, value: 0.25 },
    ];
    expect(isStaticTariff(slots)).toBe(true);
  });

  test("returns false when values differ", () => {
    const slots = [
      { start: 1735689600000, end: 1735690500000, value: 0.25 },
      { start: 1735690500000, end: 1735691400000, value: 0.3 },
      { start: 1735691400000, end: 1735692300000, value: 0.25 },
    ];
    expect(isStaticTariff(slots)).toBe(false);
  });
});

describe("adjustedSolar", () => {
  const hour = 3600 * 1000;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 10, 28, 11, 0));
  });
  afterEach(() => vi.useRealTimers());

  const solar = (nowcast?: number) => {
    const now = Date.now();
    return {
      scale: 0.5,
      nowcast,
      today: { energy: 1000, complete: true },
      tomorrow: { energy: 1000, complete: true },
      timeseries: [
        { ts: now - hour, val: 1000 },
        { ts: now + hour, val: 1000 },
        { ts: now + 24 * hour, val: 1000 },
      ],
    };
  };

  test("long-term scale without nowcast", () => {
    const res = adjustedSolar(solar());
    expect(res?.today?.energy).toBe(500);
    expect(res?.timeseries?.map((e) => e.val)).toEqual([500, 500, 500]);
  });

  test("nowcast fades back to the scale over the rest of today", () => {
    const res = adjustedSolar(solar(0.1));
    // 1h ahead: half nowcast, half scale. Past slot keeps the nowcast, tomorrow the scale
    const vals = res?.timeseries?.map((e) => e.val) ?? [];
    expect(vals[0]).toBeCloseTo(100, 6);
    expect(vals[1]).toBeCloseTo(1000 * (0.5 + (0.1 - 0.5) * (1 / 2)), 6);
    expect(vals[2]).toBe(500);
    expect(res?.tomorrow?.energy).toBe(500);
    // remaining energy follows the adjusted slots
    expect(res?.today?.energy).toBeCloseTo(1000 * (0.5 + (0.1 - 0.5) * (1 / 2)), 6);
  });

  test("slots since the full hour keep the current correction", () => {
    const minute = 60 * 1000;
    const res = adjustedSolar({
      ...solar(0.1),
      timeseries: [
        { ts: Date.now() - 45 * minute, val: 1000 },
        { ts: Date.now() - 7 * minute, val: 1000 },
        { ts: Date.now() + 8 * minute, val: 1000 },
      ],
    });
    // no jump back to the long-term scale (500) at the start of the chart
    expect(res?.timeseries?.[0].val).toBeCloseTo(100, 6);
    expect(res?.timeseries?.[1].val).toBeCloseTo(100, 6);
    expect(res?.timeseries?.[2].val).toBeCloseTo(1000 * (0.1 + 0.4 * (8 / 120)), 6);
    // the ended slot does not count for today's remaining energy
    expect(res?.today?.energy).toBeCloseTo(1000 * (0.1 + 0.1 + 0.4 * (8 / 120)) * (1000 / 2000), 6);
  });

  describe("hold", () => {
    const held = (since: number, nowcast?: number) => ({
      ...solar(nowcast),
      hold: { ratio: 0.02, since: new Date(since).toISOString() },
      timeseries: [
        { ts: Date.now() + hour, val: 1000 },
        { ts: Date.now() + 18 * hour, val: 1000 },
        { ts: Date.now() + 60 * hour, val: 1000 },
      ],
    });

    test("carries into the next day without a nowcast", () => {
      const res = adjustedSolar(held(Date.now() - hour));
      // tomorrow is within the plateau, the day after has faded to the long-term scale
      expect(res?.timeseries?.[0].val).toBeCloseTo(20, 6);
      expect(res?.timeseries?.[1].val).toBeCloseTo(20, 6);
      expect(res?.timeseries?.[2].val).toBeCloseTo(500, 6);
    });

    test("nowcast only corrects the next slots on top of the held ratio", () => {
      const res = adjustedSolar(held(Date.now() - hour, 0.3));
      // 1h ahead: half nowcast, half held ratio. Tomorrow keeps the held ratio
      expect(res?.timeseries?.[0].val).toBeCloseTo(160, 6);
      expect(res?.timeseries?.[1].val).toBeCloseTo(20, 6);
    });
  });
});
