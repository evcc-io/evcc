import { describe, expect, test, afterEach } from "vite-plus/test";
import {
  addDays,
  browserTimeZone,
  dayKey,
  daysInMonth,
  fromParts,
  fromKeys,
  plainDate,
  plainDateOf,
  sameClock,
  setTimeZone,
  startOfDay,
  startOfHour,
  startOfSlot,
  timeKey,
  timeZone,
  utcOffset,
  dateParts,
} from "./time";

afterEach(() => setTimeZone(undefined));

describe("dateParts", () => {
  const instant = new Date("2026-03-10T18:20:30Z");

  test("named zones", () => {
    expect(dateParts(instant, "Asia/Kathmandu")).toEqual({
      year: 2026,
      month: 2,
      day: 11,
      hour: 0,
      minute: 5,
      second: 30,
    });
    expect(dateParts(instant, "America/Los_Angeles")).toMatchObject({ day: 10, hour: 11 });
    expect(dateParts(instant, "Pacific/Auckland")).toMatchObject({ day: 11, hour: 7 });
  });

  test("midnight is hour 0", () => {
    expect(dateParts(new Date("2026-03-10T23:00:00Z"), "Europe/Berlin")).toMatchObject({
      day: 11,
      hour: 0,
    });
  });

  test("browser zone without instance zone", () => {
    expect(timeZone()).toBeUndefined();
    expect(dateParts(instant)).toEqual({
      year: instant.getFullYear(),
      month: instant.getMonth(),
      day: instant.getDate(),
      hour: instant.getHours(),
      minute: instant.getMinutes(),
      second: instant.getSeconds(),
    });
  });

  test("invalid date", () => {
    expect(dateParts(new Date(NaN), "Europe/Berlin").hour).toBeNaN();
    expect(fromKeys("", "07:00", "Europe/Berlin").getTime()).toBeNaN();
  });

  test("instance zone", () => {
    setTimeZone("Pacific/Auckland");
    expect(dateParts(instant)).toMatchObject({ day: 11, hour: 7 });
    expect(dayKey(instant)).toBe("2026-03-11");
    expect(timeKey(instant)).toBe("07:20");
  });
});

describe("zones", () => {
  test("unknown zone falls back to the browser zone", () => {
    setTimeZone("Not/AZone");
    expect(timeZone()).toBeUndefined();
    setTimeZone("Europe/Berlin");
    expect(timeZone()).toBe("Europe/Berlin");
    setTimeZone("");
    expect(timeZone()).toBeUndefined();
    expect(browserTimeZone()).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone);
  });

  test("utc offset", () => {
    const winter = new Date("2026-01-15T12:00:00Z");
    expect(utcOffset("Europe/Berlin", winter)).toBe("+01:00");
    expect(utcOffset("Asia/Kathmandu", winter)).toBe("+05:45");
    expect(utcOffset("America/St_Johns", winter)).toBe("-03:30");
    expect(utcOffset("UTC", winter)).toBe("+00:00");
    expect(utcOffset("Not/AZone", winter)).toBe("");
  });

  test("same clock", () => {
    expect(sameClock("Europe/Berlin", "Europe/Amsterdam")).toBe(true);
    // same offset in winter only
    expect(sameClock("Europe/Berlin", "Africa/Lagos")).toBe(false);
    // same offset in summer only
    expect(sameClock("America/Los_Angeles", "America/Phoenix")).toBe(false);
    expect(sameClock("Europe/Berlin", "Europe/London")).toBe(false);
  });
});

describe("fromParts", () => {
  const iso = (d: Date) => d.toISOString();

  test("regular time", () => {
    expect(iso(fromParts(2026, 0, 15, 7, 30, 0, "Europe/Berlin"))).toBe("2026-01-15T06:30:00.000Z");
    expect(iso(fromParts(2026, 6, 15, 7, 30, 0, "Europe/Berlin"))).toBe("2026-07-15T05:30:00.000Z");
    expect(iso(fromParts(2026, 0, 15, 7, 30, 0, "Asia/Kathmandu"))).toBe(
      "2026-01-15T01:45:00.000Z"
    );
  });

  test("skipped time moves forward", () => {
    // 02:30 does not exist on 2026-03-29 in Berlin, becomes 03:30 CEST
    expect(iso(fromParts(2026, 2, 29, 2, 30, 0, "Europe/Berlin"))).toBe("2026-03-29T01:30:00.000Z");
    // midnight does not exist on 2026-09-06 in Santiago
    expect(iso(fromParts(2026, 8, 6, 0, 0, 0, "America/Santiago"))).toBe(
      "2026-09-06T04:00:00.000Z"
    );
  });

  test("repeated time takes the first", () => {
    // 02:30 happens twice on 2026-10-25 in Berlin, CEST comes first
    expect(iso(fromParts(2026, 9, 25, 2, 30, 0, "Europe/Berlin"))).toBe("2026-10-25T00:30:00.000Z");
    // southern hemisphere, half hour shift
    expect(iso(fromParts(2026, 3, 5, 1, 45, 0, "Australia/Lord_Howe"))).toBe(
      "2026-04-04T14:45:00.000Z"
    );
  });

  test("day and month overflow", () => {
    expect(iso(fromParts(2026, 0, 32, 0, 0, 0, "Europe/Berlin"))).toBe("2026-01-31T23:00:00.000Z");
    expect(iso(fromParts(2026, 12, 1, 0, 0, 0, "Europe/Berlin"))).toBe("2026-12-31T23:00:00.000Z");
  });
});

test("plain dates", () => {
  expect(plainDate(2026, 3, 0)).toMatchObject({ year: 2026, month: 2, day: 28 });
  expect(plainDate(2026, 13, 1)).toMatchObject({ year: 2027, month: 1, day: 1 });
  expect(plainDate(2026, 3, 1).ts).toBeGreaterThan(plainDate(2026, 2, 28).ts);
  expect(daysInMonth(2028, 2)).toBe(29);

  // 23:30 utc is the next day in Auckland
  setTimeZone("Pacific/Auckland");
  expect(plainDateOf(new Date("2026-12-31T23:30:00Z"))).toMatchObject({
    year: 2027,
    month: 1,
    day: 1,
  });
});

describe("day math", () => {
  test("start of day", () => {
    setTimeZone("America/Los_Angeles");
    const instant = new Date("2026-03-10T05:00:00Z"); // March 9, 22:00 PDT
    expect(startOfDay(instant).toISOString()).toBe("2026-03-09T07:00:00.000Z");
  });

  test("day starts after a skipped midnight", () => {
    setTimeZone("America/Santiago");
    const noon = new Date("2026-09-06T16:00:00Z");
    expect(startOfDay(noon).toISOString()).toBe("2026-09-06T04:00:00.000Z"); // 01:00
    expect(startOfDay(addDays(noon, 1)).toISOString()).toBe("2026-09-07T03:00:00.000Z"); // 00:00
  });

  test("hours", () => {
    setTimeZone("Asia/Kathmandu");
    const instant = new Date("2026-03-10T18:20:30Z"); // 00:05:30
    expect(startOfHour(instant).toISOString()).toBe("2026-03-10T18:15:00.000Z");
    expect(startOfSlot(instant).toISOString()).toBe("2026-03-10T18:15:00.000Z");
    expect(fromKeys("2026-03-11", "07:30").toISOString()).toBe("2026-03-11T01:45:00.000Z");
    expect(fromKeys("2026-03-11").toISOString()).toBe("2026-03-10T18:15:00.000Z");
    expect(fromKeys("2026-03-11", "07:30:15").toISOString()).toBe("2026-03-11T01:45:15.000Z");
  });

  test("incomplete keys are invalid", () => {
    expect(fromKeys("", "07:30").getTime()).toBeNaN();
    expect(fromKeys("2026-03-11", "7").getTime()).toBeNaN();
    expect(fromKeys("2026-03-11", "").getTime()).toBeNaN();
  });

  test("start of hour in the repeated hour", () => {
    setTimeZone("Europe/Berlin");
    // 02:30 for the second time on 2026-10-25
    const second = new Date("2026-10-25T01:30:00Z");
    expect(startOfHour(second).toISOString()).toBe("2026-10-25T01:00:00.000Z");
  });

  test("start of hour with a half hour shift", () => {
    setTimeZone("Australia/Lord_Howe");
    // 01:45 for the second time on 2026-04-05, the hour restarts at 01:30
    const second = new Date("2026-04-04T15:15:00Z");
    expect(startOfHour(second).toISOString()).toBe("2026-04-04T15:00:00.000Z");
    // 02:45 on 2026-10-04, the hour starts at 02:30
    const skipped = new Date("2026-10-03T15:45:00Z");
    expect(startOfHour(skipped).toISOString()).toBe("2026-10-03T15:30:00.000Z");
  });

  test("addDays keeps the wall clock across daylight saving changes", () => {
    setTimeZone("Europe/Berlin");
    const before = new Date("2026-03-28T06:00:00Z"); // 07:00 CET
    expect(addDays(before, 1).toISOString()).toBe("2026-03-29T05:00:00.000Z"); // 07:00 CEST
    expect(addDays(before, -27).toISOString()).toBe("2026-03-01T06:00:00.000Z");
  });

  test("addDays keeps the instant for zero days and the milliseconds", () => {
    setTimeZone("Europe/Berlin");
    // 02:30 for the second time on 2026-10-25
    expect(addDays(new Date("2026-10-25T01:30:00Z"), 0).toISOString()).toBe(
      "2026-10-25T01:30:00.000Z"
    );
    expect(addDays(new Date("2026-06-01T10:00:00.789Z"), 1).toISOString()).toBe(
      "2026-06-02T10:00:00.789Z"
    );
  });
});
