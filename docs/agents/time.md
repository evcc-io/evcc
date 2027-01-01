# Time and Time Zones

evcc has one time zone per instance. Backend and UI both use it. The time zone of the browser never matters, so a user abroad sees and edits the same times as at home.

## Model

- The setting `timezone` holds an IANA name (`Europe/Berlin`) and is edited in the site settings. Without it the system time zone applies.
- It is assigned to `time.Local` once at startup, right after the database opens (`configureTimezone`). A change needs a restart.
- The state key `timezone` publishes the IANA name in use. It is empty where the system time zone has no name (Windows, gokrazy). The UI then falls back to browser time.
- The state key `timezoneConfigured` publishes the saved setting, empty if unset. It differs from `timezone` between saving and the restart.
- Instants cross the API as RFC 3339 strings or unix timestamps. Wall clock values (`"07:30"`, weekdays, `"2026-03-29"`) carry no time zone and are read in the instance time zone.
- Nothing is stored per record or per user. A per-user display preference could be added later without changing this model.

## Daylight saving

One rule on both sides: a skipped wall clock time moves forward, a repeated one takes the first pass. This is what Temporal calls `compatible`.

- Go: `time.Date` does not define its result around a transition. Use `util.NextOccurrences` for recurring times.
- A day starts at the first instant of the local date. That is not midnight where daylight saving skips it.

## Backend rules

- Use `time.Local` and `time.Now()`. No `time.LoadLocation` for the instance time zone. Tariffs bound to a market time zone are the exception.
- SQL never converts to local time. No `'localtime'` modifier: the SQLite driver reads the system time zone itself and ignores `time.Local`. Select the timestamp and bucket in Go, or pass bounds computed in Go.
- Datetime columns are stored as text with their UTC offset. Compare and sort them with `unixepoch(column)`, not as text.
- The daily energy rollup is keyed by local day. `metrics.LoadDaily` drops it when the time zone changed, it is rebuilt in the background.

## Frontend rules

- `assets/js/utils/time.ts` is the only place with time zone math. Components do not call `getHours`, `getDate`, `getDay`, `getMonth`, `getFullYear`, `setHours`, `setDate`, `new Date(year, month, day)`, `toDateString` or `toLocale*String`.
- Reading: `dateParts(date)`. Building: `fromParts(year, month, day, hour, minute)` or `fromKeys("YYYY-MM-DD", "HH:mm")`. Stepping: `startOfDay`, `addDays`. Keys for date and time inputs: `dayKey`, `timeKey`.
- Dates without a time (navigation, month lengths): `plainDate`, `plainDateOf`, `daysInMonth`. Their month is 1..12, unlike `dateParts` and `fromParts` which follow `Date` with 0..11.
- Formatting goes through `mixins/formatter.ts`, which adds the time zone. No `Intl.DateTimeFormat` elsewhere.
- Labels without a date (weekday and month names, `"HH:mm"` strings) use `fmtWeekdayByIndex`, `fmtMonthByIndex` and `fmtTimeStr`. They format a fixed UTC date, so no time zone can shift them.
- ECharts places the ticks of a time axis in browser time. Pass them explicitly, see `forecastXAxes`.
- The "Temporal subset" section of `time.ts` is the part to replace once all supported browsers have Temporal.

## Tests

- Playwright runs the browser in `Pacific/Auckland` and evcc in `Europe/Berlin` (`SERVER_TZ` in `tests/evcc.ts`). Expected values are computed in `SERVER_TZ`, never with the local `Date` getters.
- Vitest: tests that depend on a time zone call `setTimeZone` and reset it. They must pass under any process `TZ`.
- Go: tests that depend on a time zone set `time.Local` and restore it.
