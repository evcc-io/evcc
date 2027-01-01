import { afterEach, describe, expect, test } from "vite-plus/test";
import { forecastXAxes, tooltipTable } from "./echarts";
import { setTimeZone, dateParts } from "@/utils/time";

describe("forecastXAxes", () => {
  afterEach(() => setTimeZone(undefined));

  test("ticks follow the instance time zone", () => {
    setTimeZone("Asia/Kathmandu");
    const start = Date.parse("2026-03-10T15:00:00Z"); // 20:45
    const end = Date.parse("2026-03-12T15:00:00Z");
    const midnights = ["2026-03-10T18:15:00.000Z", "2026-03-11T18:15:00.000Z"].map((d) =>
      Date.parse(d)
    );

    const [hourAxis, dayAxis] = forecastXAxes(
      start,
      end,
      (d) => String(dateParts(d).hour),
      () => "day",
      6
    ) as any[];

    // day lines at local midnight, the range edges stay hidden as min and max line
    expect(dayAxis.axisTick.customValues).toEqual([start, ...midnights, end]);

    const labels: number[] = hourAxis.axisLabel.customValues;
    expect(labels.slice(0, 3).map((t) => new Date(t).toISOString())).toEqual([
      "2026-03-10T18:15:00.000Z", // 00:00
      "2026-03-11T00:15:00.000Z", // 06:00
      "2026-03-11T06:15:00.000Z", // 12:00
    ]);
    expect(hourAxis.axisLabel.formatter(labels[0])).toBe("0\nday");
    expect(hourAxis.axisLabel.formatter(labels[1])).toBe("6");
  });

  test("every day gets a line when the start time is skipped on a later day", () => {
    setTimeZone("America/Nuuk");
    const start = Date.parse("2026-03-27T01:00:00Z"); // Thursday 23:00, skipped on Saturday
    const end = Date.parse("2026-03-31T01:00:00Z");

    const [, dayAxis] = forecastXAxes(start, end, String, String) as any[];

    const days: number[] = dayAxis.axisTick.customValues.slice(1, -1);
    expect(days.map((t) => new Date(t).toISOString())).toEqual([
      "2026-03-27T02:00:00.000Z",
      "2026-03-28T02:00:00.000Z",
      "2026-03-29T01:00:00.000Z",
      "2026-03-30T01:00:00.000Z",
    ]);
  });
});

describe("tooltipTable", () => {
  test("escapes head, headers and names", () => {
    const html = tooltipTable("<img a>", [{ name: "<img b>", values: ["1"] }], ["<img c>"]);
    expect(html).not.toContain("<img");
    expect(html).toContain("&lt;img a&gt;");
    expect(html).toContain("&lt;img b&gt;");
    expect(html).toContain("&lt;img c&gt;");
  });
});
