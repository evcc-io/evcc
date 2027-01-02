import { describe, expect, test } from "vite-plus/test";
import { formatLocation, mapScale, mapTiles, parseLocation } from "./location";

describe("parseLocation", () => {
  test("coordinates", () => {
    expect(parseLocation("52.5156, 13.3801")).toEqual({ lat: 52.5156, lon: 13.3801 });
    expect(parseLocation(" 52.5156 13.3801 ")).toEqual({ lat: 52.5156, lon: 13.3801 });
    expect(parseLocation("-33.86;151.2")).toEqual({ lat: -33.86, lon: 151.2 });
    expect(parseLocation("52.51557123,13.38006987")).toEqual({ lat: 52.5156, lon: 13.3801 });
  });
  test("not coordinates", () => {
    expect(parseLocation("")).toBeNull();
    expect(parseLocation("Unter den Linden 77")).toBeNull();
    expect(parseLocation("10117 Berlin")).toBeNull();
    expect(parseLocation("91, 13")).toBeNull();
    expect(parseLocation("52, 181")).toBeNull();
  });
});

test("formatLocation", () => {
  expect(formatLocation({ lat: 52.51557, lon: 13.38007 })).toBe("52.5156, 13.3801");
  expect(parseLocation(formatLocation({ lat: -0.5, lon: 7 }))).toEqual({ lat: -0.5, lon: 7 });
});

describe("map", () => {
  test("tiles surround the location", () => {
    const tiles = mapTiles({ lat: 52.5156, lon: 13.3801 }, 17);
    expect(tiles).toHaveLength(9);
    const center = tiles[4]!;
    expect(center.url).toBe("https://tile.openstreetmap.org/17/70407/42988.png");
    expect(center.left).toBeLessThanOrEqual(0);
    expect(center.left).toBeGreaterThan(-256);
    expect(center.top).toBeLessThanOrEqual(0);
    expect(center.top).toBeGreaterThan(-256);
  });
  test("scale", () => {
    // about 0.73 m per px at zoom 17 in Berlin
    expect(100 * mapScale(52.5156, 17)).toBeCloseTo(137.6, 0);
  });
});
