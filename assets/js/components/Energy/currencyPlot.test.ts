import { describe, expect, test } from "vite-plus/test";
import {
  currencyChartSign,
  currencyDisplaySign,
  currencyPlotValue,
  currencyDirectionValue,
  currencySeriesValue,
} from "./currencyPlot";

describe("currencyPlotValue", () => {
  test("puts grid import cost above and export revenue below", () => {
    expect(currencyPlotValue("grid", "energy", { cost: 0.6 })).toBe(0.6);
    expect(currencyPlotValue("grid", "returnEnergy", { returnCost: 0.1 })).toBe(-0.1);
  });

  test("turns a negative import price into a credit", () => {
    expect(currencyPlotValue("grid", "energy", { cost: -0.2 })).toBe(-0.2);
  });

  test("puts production, battery and consumption costs below", () => {
    expect(currencyPlotValue("pv", "energy", { cost: 1.2 })).toBe(-1.2);
    expect(currencyPlotValue("battery", "energy", { cost: 0.4 })).toBe(-0.4);
    expect(currencyPlotValue("battery", "returnEnergy", { returnCost: 0.3 })).toBe(-0.3);
    expect(currencyPlotValue("consumer", "energy", { cost: 0.8 })).toBe(-0.8);
    expect(currencyPlotValue("loadpoint", "energy", { cost: 0.5 })).toBe(-0.5);
  });

  test("puts overview costs above and feed-in below", () => {
    expect(currencyPlotValue("meter", "energy", { cost: 0.1 })).toBe(-0.1);
    expect(currencyPlotValue("meter", "returnEnergy", { returnCost: 0.6 })).toBe(0.6);
  });
});

describe("currencyDisplaySign", () => {
  test("flips a chart that only has costs", () => {
    expect(currencyDisplaySign(0, 1.2)).toBe(-1);
  });

  test("keeps credits, mixed signs and empty charts", () => {
    expect(currencyDisplaySign(0.4, 0)).toBe(1);
    expect(currencyDisplaySign(0.1, 0.6)).toBe(1);
    expect(currencyDisplaySign(0, 0)).toBe(1);
  });
});

describe("currencySeriesValue", () => {
  test("shows overview feed-in and grid export as the negative bar", () => {
    const overview = [{ data: [{ returnCost: 0.6 }] }, { data: [{ cost: 0.1 }] }];
    const sign = currencyChartSign("meter", overview);
    expect(sign).toBe(1);
    expect(currencySeriesValue("meter", overview[0]!.data, sign)).toBe(0.6);
    expect(currencySeriesValue("meter", overview[1]!.data, sign)).toBe(-0.1);

    const grid = [{ data: [{ cost: 0.6, returnCost: 0.1 }] }];
    const gridSign = currencyChartSign("grid", grid);
    expect(currencyDirectionValue("grid", "energy", grid[0]!.data, gridSign)).toBe(0.6);
    expect(currencyDirectionValue("grid", "returnEnergy", grid[0]!.data, gridSign)).toBe(-0.1);
  });

  test("keeps a one-sided chart positive", () => {
    const exportOnly = [{ data: [{ returnCost: 0.1 }] }];
    const sign = currencyChartSign("grid", exportOnly);
    expect(sign).toBe(-1);
    expect(currencySeriesValue("grid", exportOnly[0]!.data, sign)).toBe(0.1);
  });
});
