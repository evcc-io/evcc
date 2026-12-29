import { describe, expect, test } from "vite-plus/test";
import {
  parseKey,
  parseQueryString,
  buildQuery,
  extractQueryString,
  fadeDirections,
} from "./configModal";

describe("parseKey", () => {
  test("parses bracket notation", () => {
    expect(parseKey("meter")).toEqual({ name: "meter" });
    expect(parseKey("meter[type:grid]")).toEqual({ name: "meter", type: "grid" });
    expect(parseKey("meter[choices:pv,battery]")).toEqual({
      name: "meter",
      choices: ["pv", "battery"],
    });
    expect(parseKey("meter[type:battery;focus:capacity]")).toEqual({
      name: "meter",
      type: "battery",
      focus: "capacity",
    });
  });
});

describe("parseQueryString", () => {
  test("parses basic queries", () => {
    expect(parseQueryString("")).toEqual([]);
    expect(parseQueryString("messaging")).toEqual([{ name: "messaging" }]);
    expect(parseQueryString("meter=1")).toEqual([{ name: "meter", id: 1 }]);
    expect(parseQueryString("messaging=")).toEqual([{ name: "messaging" }]);
  });

  test("parses multiple modals", () => {
    expect(parseQueryString("meter=1&vehicle=2")).toEqual([
      { name: "meter", id: 1 },
      { name: "vehicle", id: 2 },
    ]);
  });

  test("parses type and choices", () => {
    expect(parseQueryString("meter[type:grid]=1")).toEqual([
      { name: "meter", type: "grid", id: 1 },
    ]);
    expect(parseQueryString("meter[type:battery;focus:capacity]=1")).toEqual([
      { name: "meter", type: "battery", focus: "capacity", id: 1 },
    ]);
    expect(parseQueryString("meter[choices:pv,battery]")).toEqual([
      { name: "meter", choices: ["pv", "battery"] },
    ]);
  });

  test("handles edge cases", () => {
    expect(parseQueryString("meter=1&callbackCompleted=true")).toEqual([{ name: "meter", id: 1 }]);
    expect(parseQueryString("meter%5Btype%3Agrid%5D=1")).toEqual([
      { name: "meter", type: "grid", id: 1 },
    ]);
    expect(parseQueryString("meter=abc")).toEqual([{ name: "meter" }]);
  });
});

describe("buildQuery", () => {
  test("builds query objects", () => {
    expect(buildQuery([])).toEqual({});
    expect(buildQuery([{ name: "messaging" }])).toEqual({ messaging: "" });
    expect(buildQuery([{ name: "meter", id: 1 }])).toEqual({ meter: "1" });
    expect(buildQuery([{ name: "meter", type: "grid", id: 1 }])).toEqual({
      "meter[type:grid]": "1",
    });
    expect(buildQuery([{ name: "meter", choices: ["pv", "battery"] }])).toEqual({
      "meter[choices:pv,battery]": "",
    });
    expect(buildQuery([{ name: "meter", type: "battery", id: 1, focus: "capacity" }])).toEqual({
      "meter[type:battery;focus:capacity]": "1",
    });
    expect(
      buildQuery([
        { name: "meter", id: 1 },
        { name: "vehicle", id: 2 },
      ])
    ).toEqual({ meter: "1", vehicle: "2" });
  });
});

describe("extractQueryString", () => {
  test("extracts query from paths", () => {
    expect(extractQueryString("/config?meter=1")).toBe("meter=1");
    expect(extractQueryString("/config")).toBe("");
    expect(extractQueryString("/#/config?meter=1")).toBe("meter=1");
    expect(extractQueryString("/config?meter=1&vehicle=2")).toBe("meter=1&vehicle=2");
    expect(extractQueryString("/config?meter=1#vehicles")).toBe("meter=1");
  });
});

describe("fadeDirections", () => {
  const a = { name: "a" };
  const b = { name: "b" };

  test("root open/close keeps vertical fade", () => {
    expect(fadeDirections([], [a])).toEqual({});
    expect(fadeDirections([a], [])).toEqual({});
  });

  test("nested open slides forward", () => {
    expect(fadeDirections([a], [a, b])).toEqual({ a: "left", b: "right" });
  });

  test("nested close slides backward", () => {
    expect(fadeDirections([a, b], [a])).toEqual({ b: "right", a: "left" });
  });

  test("wizard branches vertically", () => {
    const w = { name: "onboarding" };
    expect(fadeDirections([w], [w, a])).toEqual({});
    expect(fadeDirections([w, a], [w])).toEqual({});
    expect(fadeDirections([w, a], [w, a, b])).toEqual({ a: "left", b: "right" });
  });

  test("same top keeps running transition", () => {
    expect(fadeDirections([a], [{ name: "a", id: 1 }])).toBeUndefined();
    expect(fadeDirections([a, b], [a, b])).toBeUndefined();
  });
});
