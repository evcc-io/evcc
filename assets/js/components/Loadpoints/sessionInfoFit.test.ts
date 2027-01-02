import { describe, expect, test } from "vite-plus/test";
import { fitColumns } from "./sessionInfoFit";

// five stats of 80px each, 20px gaps
const WIDTHS = [80, 80, 80, 80, 80];
const GAP = 20;

describe("fitColumns", () => {
  test("shows everything and no dropdown when all stats fit", () => {
    // 5 * 80 + 4 * 20 = 480
    expect(fitColumns(WIDTHS, 480, GAP)).toBe(5);
    expect(fitColumns(WIDTHS, 1000, GAP)).toBe(5);
  });

  test("moves the rest into a dropdown when space is short", () => {
    // one pixel short: dropdown (80) + gap (20) needs room as well
    // k=4: 4*80 + 3*20 + 20 + 80 = 480 > 479, k=3: 3*80 + 2*20 + 20 + 80 = 380 fits
    expect(fitColumns(WIDTHS, 479, GAP)).toBe(3);
    expect(fitColumns(WIDTHS, 380, GAP)).toBe(3);
  });

  test("reserves room for the widest stat the dropdown can show", () => {
    // the last stat is wide, so a dropdown holding it needs more space
    const widths = [80, 80, 80, 200];
    // everything: 3*80 + 200 + 3*20 = 500
    expect(fitColumns(widths, 500, GAP)).toBe(4);
    // 499: three columns plus a dropdown for the wide one would need 500 as well,
    // so only two columns stay: 2*80 + 20 + 20 + max(80, 200) = 400
    expect(fitColumns(widths, 499, GAP)).toBe(2);
    expect(fitColumns(widths, 400, GAP)).toBe(2);
    // 399: one column plus dropdown: 80 + 20 + 200 = 300
    expect(fitColumns(widths, 399, GAP)).toBe(1);
    expect(fitColumns(widths, 300, GAP)).toBe(1);
    expect(fitColumns(widths, 299, GAP)).toBe(0);
  });

  test("falls back to dropdown only when not even one column plus dropdown fits", () => {
    // k=1: 80 + 20 + 80 = 180
    expect(fitColumns(WIDTHS, 179, GAP)).toBe(0);
    expect(fitColumns(WIDTHS, 180, GAP)).toBe(1);
    expect(fitColumns(WIDTHS, 100, GAP)).toBe(0);
  });

  test("handles empty and unmeasurable layouts", () => {
    expect(fitColumns([], 500, GAP)).toBe(0);
    expect(fitColumns(WIDTHS, 0, GAP)).toBe(0);
    expect(fitColumns(WIDTHS, -10, GAP)).toBe(0);
    expect(fitColumns(WIDTHS, NaN, GAP)).toBe(0);
  });

  test("a single stat is shown when it fits and left to the dropdown otherwise", () => {
    expect(fitColumns([80], 80, GAP)).toBe(1);
    expect(fitColumns([80], 79, GAP)).toBe(0);
  });
});
