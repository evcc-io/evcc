import { reactive } from "vue";

// Date math in the instance time zone. Without one (undefined) everything
// follows the browser zone through the native Date getters.

const state = reactive<{ timeZone?: string }>({});

// a zone the browser does not know falls back to the browser zone
export function setTimeZone(timeZone?: string) {
  state.timeZone = timeZone && isTimeZone(timeZone) ? timeZone : undefined;
}

export function isTimeZone(timeZone: string): boolean {
  try {
    format(timeZone);
    return true;
  } catch {
    return false;
  }
}

export function timeZone(): string | undefined {
  return state.timeZone;
}

/** IANA name of the browser time zone, undefined if it has none. */
export function browserTimeZone(): string | undefined {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined;
}

/** Wall clock fields like the Date getters: month 0..11. */
export interface DateParts {
  year: number;
  month: number;
  day: number;
  hour: number;
  minute: number;
  second: number;
}

export const HOUR_MS = 60 * 60 * 1000;
export const DAY_MS = 24 * HOUR_MS;
export const SLOT_MS = 15 * 60 * 1000;

export function dateParts(date: Date | number, tz = state.timeZone): DateParts {
  const d = new Date(date);
  // Intl throws on an invalid date, the getters return NaN
  if (tz && !isNaN(d.getTime())) return partsIn(d.getTime(), tz);
  return {
    year: d.getFullYear(),
    month: d.getMonth(),
    day: d.getDate(),
    hour: d.getHours(),
    minute: d.getMinutes(),
    second: d.getSeconds(),
  };
}

/**
 * Instant of a wall clock time, month 0..11. Out of range values overflow like
 * the Date constructor. A skipped time moves forward, a repeated one takes the first.
 */
export function fromParts(
  year: number,
  month: number,
  day = 1,
  hour = 0,
  minute = 0,
  second = 0,
  tz = state.timeZone
): Date {
  if (!tz) return new Date(year, month, day, hour, minute, second);
  const wall = Date.UTC(year, month, day, hour, minute, second);
  return new Date(isNaN(wall) ? NaN : instantIn(wall, tz));
}

/** Instant of a "YYYY-MM-DD" day and "HH:mm" time, as date and time inputs report them. */
export function fromKeys(day: string, time = "00:00", tz = state.timeZone): Date {
  const m = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2})(?::(\d{2}))?$/.exec(`${day} ${time}`);
  if (!m) return new Date(NaN);
  const [year, month, date, hour, minute, second] = m.slice(1).map((v) => Number(v ?? 0));
  return fromParts(year!, month! - 1, date, hour, minute, second, tz);
}

export function startOfDay(date: Date | number, tz = state.timeZone): Date {
  const { year, month, day } = dateParts(date, tz);
  return fromParts(year, month, day, 0, 0, 0, tz);
}

/** Start of the 15 minute slot. The same in every time zone, UTC offsets are multiples of it. */
export function startOfSlot(date: Date | number): Date {
  const ts = new Date(date).getTime();
  return new Date(ts - (ts % SLOT_MS));
}

/** Start of the wall clock hour. Not rebuilt from its fields, so the repeated hour keeps its pass. */
export function startOfHour(date: Date | number, tz = state.timeZone): Date {
  const ts = new Date(date).getTime();
  const { minute, second } = dateParts(ts, tz);
  const res = ts - (ts % 1000) - (minute * 60 + second) * 1000;
  // an offset change by a fraction of an hour inside this hour: it starts at the change
  const rest = dateParts(res, tz).minute;
  return new Date(rest ? res + (60 - rest) * 60 * 1000 : res);
}

/** Same wall clock time the given number of days later. */
export function addDays(date: Date | number, days: number, tz = state.timeZone): Date {
  const ts = new Date(date).getTime();
  if (!days) return new Date(ts);
  const { year, month, day, hour, minute, second } = dateParts(ts, tz);
  const ms = ts - Math.floor(ts / 1000) * 1000;
  return new Date(fromParts(year, month, day + days, hour, minute, second, tz).getTime() + ms);
}

/** A date without time zone like Temporal.PlainDate: month 1..12, ts orders and compares them. */
export interface PlainDate {
  year: number;
  month: number;
  day: number;
  ts: number;
}

/** Out of range values overflow into the neighbouring months and years. */
export function plainDate(year: number, month: number, day: number): PlainDate {
  const d = new Date(Date.UTC(year, month - 1, day));
  return {
    year: d.getUTCFullYear(),
    month: d.getUTCMonth() + 1,
    day: d.getUTCDate(),
    ts: d.getTime(),
  };
}

/** Date of an instant. */
export function plainDateOf(date: Date | number, tz = state.timeZone): PlainDate {
  const { year, month, day } = dateParts(date, tz);
  return plainDate(year, month + 1, day);
}

/** Number of days of a month, 1..12. */
export function daysInMonth(year: number, month: number): number {
  return plainDate(year, month + 1, 0).day;
}

/** Current utc offset like "+01:00", empty for an unknown zone. */
export function utcOffset(tz: string, date: Date | number = Date.now()): string {
  if (!isTimeZone(tz)) return "";
  const minutes = offsetIn(new Date(date).getTime(), tz) / 60000;
  const abs = Math.abs(minutes);
  return `${minutes < 0 ? "-" : "+"}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

/** Both time zones (IANA names) show the same wall clock, in January and in July. */
export function sameClock(tz: string, otherTz: string): boolean {
  const year = new Date().getUTCFullYear();
  return [Date.UTC(year, 0, 1), Date.UTC(year, 6, 1)].every(
    (ts) => utcOffset(tz, ts) === utcOffset(otherTz, ts)
  );
}

/** No time zone is set and the system one is unknown or not what the browser shows. */
export function timeZoneMissing(configured?: string, system?: string): boolean {
  // set, or the state has not arrived yet
  if (configured !== "") return false;
  const browser = browserTimeZone();
  return !system || (!!browser && !sameClock(system, browser));
}

const pad = (value: number) => String(value).padStart(2, "0");

/** "YYYY-MM-DD" */
export function dayKey(date: Date | number, tz = state.timeZone): string {
  const { year, month, day } = dateParts(date, tz);
  return `${year}-${pad(month + 1)}-${pad(day)}`;
}

/** "HH:mm" */
export function timeKey(date: Date | number, tz = state.timeZone): string {
  const { hour, minute } = dateParts(date, tz);
  return `${pad(hour)}:${pad(minute)}`;
}

// ---- Temporal subset ----
// The only code that knows how a time zone works. Each function names its Temporal replacement.

const formats = new Map<string, Intl.DateTimeFormat>();

// stays for isTimeZone, the rest of it goes with partsIn
function format(tz: string): Intl.DateTimeFormat {
  let res = formats.get(tz);
  if (!res) {
    // fixed locale, the parts are parsed
    res = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      // not hourCycle, older Safari ignores it and reports 12 hour values
      hour12: false,
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      second: "numeric",
    });
    formats.set(tz, res);
  }
  return res;
}

// Temporal: the fields of Temporal.Instant.fromEpochMilliseconds(ts).toZonedDateTimeISO(tz),
// with month - 1
function partsIn(ts: number, tz: string): DateParts {
  const res = { year: 0, month: 0, day: 0, hour: 0, minute: 0, second: 0 };
  for (const { type, value } of format(tz).formatToParts(ts)) {
    switch (type) {
      case "month":
        res.month = Number(value) - 1;
        break;
      case "hour":
        // some engines report midnight as 24
        res.hour = Number(value) % 24;
        break;
      case "year":
      case "day":
      case "minute":
      case "second":
        res[type] = Number(value);
        break;
    }
  }
  return res;
}

// UTC offset in ms. Temporal: offsetNanoseconds / 1e6 of the same ZonedDateTime
function offsetIn(ts: number, tz: string): number {
  const p = partsIn(ts, tz);
  const wall = Date.UTC(p.year, p.month, p.day, p.hour, p.minute, p.second);
  return wall - Math.floor(ts / 1000) * 1000;
}

// Instant of a wall clock time given as UTC timestamp. Temporal: epochMilliseconds of
// plainDateTime.toZonedDateTime(tz), its default disambiguation "compatible" is the rule below
function instantIn(wall: number, tz: string): number {
  const before = offsetIn(wall - DAY_MS, tz);
  const after = offsetIn(wall + DAY_MS, tz);

  const first = wall - before;
  if (before === after || offsetIn(first, tz) === before) return first;

  const second = wall - after;
  if (offsetIn(second, tz) === after) return second;

  // skipped by a transition: keep the offset before it
  return first;
}
