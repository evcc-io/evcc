// TEMPORARY: brute force checks of the zone helper, run under several process zones (TZ).
// Delete once the time zone work is merged.
import { describe, expect, test } from "vite-plus/test";
import { fromParts, dateParts } from "./time";

const HALF_HOUR = 30 * 60 * 1000;
const START = Date.UTC(2025, 0, 1);
const END = Date.UTC(2027, 0, 1);

describe("zone helper matrix", () => {
  // the native Date is the reference for the process zone
  const local = Intl.DateTimeFormat().resolvedOptions().timeZone;

  test(`matches native Date in ${local}`, () => {
    let mismatch = "";
    for (let ts = START; ts < END && !mismatch; ts += HALF_HOUR) {
      const d = new Date(ts);
      const p = dateParts(ts, local);
      const native = [
        d.getFullYear(),
        d.getMonth(),
        d.getDate(),
        d.getHours(),
        d.getMinutes(),
        d.getDay(),
      ];
      if (`${[p.year, p.month, p.day, p.hour, p.minute, p.weekday]}` !== `${native}`) {
        mismatch = `parts at ${d.toISOString()}`;
      }

      // every wall clock half hour of utc dates, hits skipped and repeated times
      const w = new Date(ts);
      const args = [
        w.getUTCFullYear(),
        w.getUTCMonth(),
        w.getUTCDate(),
        w.getUTCHours(),
        w.getUTCMinutes(),
      ] as const;
      const want = new Date(...args).getTime();
      const got = fromParts(...args, 0, local).getTime();
      if (want !== got) {
        mismatch = `fromParts ${args}: ${new Date(got).toISOString()} != ${new Date(want).toISOString()}`;
      }
    }
    expect(mismatch).toBe("");
  });

  test.each([
    "UTC",
    "Europe/Berlin",
    "Europe/London",
    "America/Santiago",
    "America/Los_Angeles",
    "America/St_Johns",
    "Asia/Kathmandu",
    "Asia/Beirut",
    "Australia/Lord_Howe",
    "Pacific/Auckland",
    "Pacific/Chatham",
  ])("round trip in %s", (tz) => {
    let failures = 0;
    for (let ts = START; ts < END; ts += HALF_HOUR) {
      const p = dateParts(ts, tz);
      const back = fromParts(p.year, p.month, p.day, p.hour, p.minute, 0, tz).getTime();
      // only the second pass of a repeated hour may differ, it maps to the first
      if (back !== ts) {
        expect(ts - back).toBeLessThanOrEqual(2 * HALF_HOUR);
        expect(ts - back).toBeGreaterThan(0);
        failures++;
      }
    }
    // two repeated hours per year at most
    expect(failures).toBeLessThanOrEqual(8);
  });
});
