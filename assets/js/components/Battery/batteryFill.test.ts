import { describe, expect, it } from "vite-plus/test";
import { fillLevels } from "./batteryFill";

describe("fillLevels", () => {
  it.each([
    { soc: 0, pvShare: 0.64, fill: 0, grid: 0, pv: 0, mix: true },
    { soc: 76, pvShare: 0.64, fill: 0.76, grid: 0.76 * 0.36, pv: 0.76 * 0.64, mix: true },
    { soc: 100, pvShare: 1, fill: 1, grid: 0, pv: 1, mix: true },
    { soc: 100, pvShare: 0, fill: 1, grid: 1, pv: 0, mix: true },
    { soc: 56, pvShare: 0.004, fill: 0.56, grid: 0.56 * 0.996, pv: 0.56 * 0.004, mix: true },
    { soc: 55, pvShare: undefined, fill: 0.55, grid: 0, pv: 0.55, mix: false },
    { soc: 140, pvShare: 1.4, fill: 1, grid: 0, pv: 1, mix: true },
    { soc: -10, pvShare: -0.2, fill: 0, grid: 0, pv: 0, mix: true },
  ])("soc $soc pvShare $pvShare", ({ soc, pvShare, fill, grid, pv, mix }) => {
    expect(fillLevels(soc, pvShare)).toEqual({ fill, grid, pv, mix });
  });
});
