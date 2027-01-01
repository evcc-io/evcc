import { defineComponent } from "vue";
import { is12hFormat } from "@/units";
import { CURRENCY, GRID_CONNECTION } from "../types/evcc";
import settings from "@/settings";
import type { DateFormat } from "@/settings";
import { DAY_MS, HOUR_MS, dayKey, startOfDay, timeKey, timeZone, dateParts } from "@/utils/time";

// dates render in the instance time zone unless options name another one
function dateTimeFormat(locale: string | undefined, options: Intl.DateTimeFormatOptions) {
  return new Intl.DateTimeFormat(locale, { timeZone: timeZone(), ...options });
}

// Extract a single part in date context, where names can differ from their
// standalone forms (German "So.", "Jan." vs "So", "Jan").
function datePart(
  date: Date,
  locale: string | undefined,
  type: Intl.DateTimeFormatPartTypes
): string {
  return (
    dateTimeFormat(locale, { weekday: "short", day: "numeric", month: "short" })
      .formatToParts(date)
      .find((part) => part.type === type)?.value ?? ""
  );
}

// Day+month(+year) in the user's date order, e.g. "17 Mai" or "Mai 17, 2025".
// Ordering and punctuation come from a reference locale (en-GB day-first,
// en-US month-first), month names stay translated. ymd is the full ISO date.
function formatDayMonth(
  date: Date,
  locale: string | undefined,
  fmt: DateFormat,
  year = false
): string {
  if (fmt === "ymd") return dayKey(date);
  const orderLocale = fmt === "mdy" ? "en-US" : "en-GB";
  const month = datePart(date, locale, "month");
  // some locales (e.g. Czech) use numeric months in date context
  const name = /\p{L}/u.test(month)
    ? month
    : dateTimeFormat(locale, { month: "short" }).format(date);
  return dateTimeFormat(orderLocale, {
    month: "short",
    day: "numeric",
    year: year ? "numeric" : undefined,
  })
    .formatToParts(date)
    .map((part) => (part.type === "month" ? name : part.value))
    .join("");
}

const CURRENCY_SYMBOLS: Record<CURRENCY, string> = {
  AUD: "$",
  BGN: "лв",
  BRL: "R$",
  CAD: "$",
  CHF: "Fr.",
  CNY: "¥",
  CZK: "Kč",
  EUR: "€",
  GBP: "£",
  HUF: "Ft",
  ILS: "₪",
  JPY: "¥",
  NZD: "$",
  NOK: "kr",
  PLN: "zł",
  RON: "lei",
  USD: "$",
  DKK: "kr",
  SEK: "kr",
  ZAR: "R",
  TRY: "₺",
  MYR: "RM",
  THB: "฿",
  BYN: "Br",
  UAH: "₴",
  RUB: "₽",
  KZT: "₸",
};

// list of currencies where energy price should be displayed in subunits (factor 100)
const ENERGY_PRICE_IN_SUBUNIT: Partial<Record<CURRENCY, string>> = {
  AUD: "c", // Australian cent
  BGN: "st", // Bulgarian stotinka
  BRL: "¢", // Brazilian centavo
  CAD: "¢", // Canadian cent
  EUR: "ct", // Euro cent
  GBP: "p", // GB pence
  ILS: "ag", // Israeli agora
  NZD: "c", // New Zealand cent
  NOK: "øre", // Norwegian øre
  PLN: "gr", // Polish grosz
  USD: "¢", // US cent
  DKK: "øre", // Danish øre
  SEK: "öre", // Swedish öre
  ZAR: "c", // South African cent
  TRY: "krş", // Türkiye kuruş
  BYN: "к.", // Belarusian kapeyka
};

export enum POWER_UNIT {
  W = "W",
  KW = "kW",
  MW = "MW",
  AUTO = "",
}

export default defineComponent({
  data() {
    return {
      POWER_UNIT,
      fmtLimit: 100,
      fmtDigits: 1,
    };
  },
  computed: {
    dateFormat(): DateFormat {
      return settings.dateFormat || "";
    },
  },
  methods: {
    energyPriceSubunit(currency: CURRENCY): string | undefined {
      if (currency === CURRENCY.CHF) {
        return this.$i18n?.locale === "de" ? "Rp." : "ct.";
      }
      return ENERGY_PRICE_IN_SUBUNIT[currency];
    },
    round(num: number, precision: number) {
      const base = 10 ** precision;
      return (Math.round(num * base) / base).toFixed(precision);
    },
    getPowerUnit(watt: number): POWER_UNIT {
      const abs = Math.abs(watt);
      return abs >= 10_000_000 ? POWER_UNIT.MW : abs >= 1000 ? POWER_UNIT.KW : POWER_UNIT.W;
    },
    fmtPhasePower(
      current?: number,
      phases?: number,
      voltage = 230,
      gridConnection?: GRID_CONNECTION
    ) {
      const factor =
        gridConnection === GRID_CONNECTION.THREE_PHASE_THREE_WIRE && phases === 3
          ? Math.sqrt(3)
          : phases || 0;
      return this.fmtW(voltage * (current || 0) * factor);
    },
    fmtW(watt = 0, format = POWER_UNIT.KW, withUnit = true, digits?: number, signed = false) {
      let unit = format;
      let d = digits;
      if (POWER_UNIT.AUTO === unit) {
        unit = watt === 0 ? POWER_UNIT.KW : this.getPowerUnit(watt);
      }
      let value = watt;
      if (POWER_UNIT.KW === unit) {
        value = watt / 1000;
      } else if (POWER_UNIT.MW === unit) {
        value = watt / 1_000_000;
      }
      if (d === undefined) {
        d =
          POWER_UNIT.KW === unit || POWER_UNIT.MW === unit || (POWER_UNIT.W !== unit && 0 === watt)
            ? 1
            : 0;
        // with a free choice of unit, four digits of kW(h) are precise enough: 1,774 kWh.
        // A forced unit keeps its decimal so columns stay aligned
        if (POWER_UNIT.AUTO === format && POWER_UNIT.KW === unit && Math.abs(value) >= 1000) {
          d = 0;
        }
      }
      return `${new Intl.NumberFormat(this.$i18n?.locale, {
        style: "decimal",
        minimumFractionDigits: d,
        maximumFractionDigits: d,
        signDisplay: signed ? "exceptZero" : "auto",
      }).format(value)}${withUnit ? ` ${unit}` : ""}`;
    },
    fmtWh(watt: number, format = POWER_UNIT.KW, withUnit = true, digits?: number, signed = false) {
      return this.fmtW(watt, format, withUnit, digits, signed) + (withUnit ? "h" : "");
    },
    // signed: explicit plus for gains, e.g. a difference
    fmtKWh(kWh: number, signed = false) {
      return this.fmtWh(kWh * 1000, POWER_UNIT.AUTO, true, undefined, signed);
    },
    fmtNumber(number: number, decimals?: number, unit?: string) {
      const style = unit ? "unit" : "decimal";
      return new Intl.NumberFormat(this.$i18n?.locale, {
        style,
        unit,
        minimumFractionDigits: decimals,
        maximumFractionDigits: decimals,
      }).format(number);
    },
    fmtGrams(gramms: number, withUnit = true) {
      let unit = "gram";
      let value = gramms;
      if (gramms >= 1000) {
        unit = "kilogram";
        value = gramms / 1000;
      }
      return new Intl.NumberFormat(this.$i18n?.locale, {
        style: withUnit ? "unit" : "decimal",
        unit,
        minimumFractionDigits: 0,
        maximumFractionDigits: 0,
      }).format(value);
    },
    fmtCo2Short(gramms = 0) {
      return `${this.fmtNumber(gramms, 0)}\u00a0g`;
    },
    fmtCo2Medium(gramms = 0) {
      return `${this.fmtNumber(gramms, 0)}\u00a0g/kWh`;
    },
    fmtCo2Long(gramms = 0) {
      return `${this.fmtNumber(gramms, 0)}\u00a0gCO₂e/kWh`;
    },
    fmtNumberToLocale(val: number, pad = 0) {
      return val.toLocaleString(this.$i18n?.locale).padStart(pad, "0");
    },
    fmtDurationToTime(date: Date) {
      const seconds = (date.getTime() - Date.now()) / 1000;
      // switch once the hour display would round up to 24:00
      if (Math.round(seconds) >= 24 * 3600) {
        return this.fmtDurationDaysHours(seconds);
      }
      return this.fmtDuration(seconds, true, "h");
    },
    fmtDurationDaysHours(seconds: number) {
      const totalHours = Math.round(seconds / 3600);
      const days = Math.floor(totalHours / 24);
      const hours = totalHours % 24;
      // @ts-expect-error - Intl.DurationFormat is a new API not yet in TS types
      if (!Intl.DurationFormat) {
        return hours ? `${days}\u202Fd ${hours}\u202Fh` : `${days}\u202Fd`;
      }
      return this.fmtDurationParts(hours ? { days, hours } : { days });
    },
    fmtDurationNs(duration = 0, withUnit = true, minUnit = "s") {
      return this.fmtDuration(duration / 1e9, withUnit, minUnit);
    },
    fmtDuration(duration = 0, withUnit = true, minUnit = "s") {
      if (duration <= 0) {
        return "—";
      }
      const roundedDuration = Math.round(duration);
      const seconds = roundedDuration % 60;
      const minutes = Math.floor(roundedDuration / 60) % 60;
      const hours = Math.floor(roundedDuration / 3600);
      let result = "";
      let unit = "";
      if (hours >= 1 || minUnit === "h") {
        result = `${this.fmtNumberToLocale(hours)}:${this.fmtNumberToLocale(minutes, 2)}`;
        unit = "h";
      } else if (minutes >= 1 || minUnit === "m") {
        result = `${this.fmtNumberToLocale(minutes)}:${this.fmtNumberToLocale(seconds, 2)}`;
        unit = "m";
      } else {
        result = `${this.fmtNumberToLocale(seconds)}`;
        unit = "s";
      }
      if (withUnit) {
        result += `\u202F${unit}`;
      }
      return result;
    },
    fmtDurationLong(seconds: number, style: "short" | "long" = "long") {
      // @ts-expect-error - Intl.DurationFormat is a new API not yet in TS types, see https://github.com/microsoft/TypeScript/issues/60608
      if (!Intl.DurationFormat) {
        // old browser fallback
        return this.fmtDuration(seconds);
      }
      const hours = Math.floor(seconds / 3600);
      const minutes = Math.floor((seconds % 3600) / 60);

      // @ts-expect-error - Intl.DurationFormat is a new API not yet in TS types, see https://github.com/microsoft/TypeScript/issues/60608
      const formatter = new Intl.DurationFormat(this.$i18n?.locale, { style });
      return formatter.format({ minutes, hours });
    },
    fmtDurationParts(parts: Record<string, number>) {
      // @ts-expect-error - Intl.DurationFormat is a new API not yet in TS types
      return new Intl.DurationFormat(this.$i18n?.locale, { style: "long" }).format(parts);
    },
    fmtDayString(date: Date) {
      return dayKey(date);
    },
    fmtTimeString(date: Date) {
      return timeKey(date);
    },
    isToday(date: Date) {
      return dayKey(new Date()) === dayKey(date);
    },
    weekdayPrefix(date: Date) {
      if (this.isToday(date)) {
        return "";
      }
      return dateTimeFormat(this.$i18n?.locale, {
        weekday: "short",
      }).format(date);
    },
    hourShort(date: Date) {
      // keep only hour and AM/PM; drops locale noise like "Uhr" (de), "h" (fr) and leading zeros
      return dateTimeFormat(this.$i18n?.locale, {
        hour: "numeric",
        hour12: is12hFormat(),
      })
        .formatToParts(date)
        .filter(({ type }) => type === "hour" || type === "dayPeriod")
        .map(({ value }) => value.replace(/^0(?=\d)/, ""))
        .join(" ");
    },
    weekdayShort(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        weekday: "short",
      }).format(date);
    },
    weekdayLong(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        weekday: "long",
      }).format(date);
    },
    fmtAbsoluteDate(date: Date) {
      const weekday = this.weekdayPrefix(date);
      const hour = dateTimeFormat(this.$i18n?.locale, {
        hour: "numeric",
        minute: "numeric",
        hour12: is12hFormat(),
      }).format(date);

      return `${weekday} ${hour}`.trim();
    },
    // "gestern"/"heute"/"morgen" within one day of now, null otherwise
    relativeDayName(date: Date) {
      const days = Math.round(
        (startOfDay(date).getTime() - startOfDay(new Date()).getTime()) / DAY_MS
      );
      if (Math.abs(days) > 1) return null;
      return new Intl.RelativeTimeFormat(this.$i18n?.locale, { numeric: "auto" }).format(
        days,
        "day"
      );
    },
    // relative day plus time, e.g. "heute 16:30", "morgen 5:00", "Freitag 12:15"
    fmtDayTime(date: Date) {
      const time = this.fmtHourMinute(date);
      const day = this.relativeDayName(date);
      return `${day ?? this.weekdayLong(date)} ${time}`;
    },
    fmtHourMinute(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        hour: "numeric",
        minute: "numeric",
        hour12: is12hFormat(),
      }).format(date);
    },
    fmtFullDateTime(date: Date) {
      const locale = this.$i18n?.locale;
      const fmt = this.dateFormat;
      if (!fmt) {
        // auto: single Intl call preserves locale-native separators (e.g. German "So., 15. Jan.,")
        return dateTimeFormat(locale, {
          weekday: "short",
          month: "short",
          day: "numeric",
          year: "numeric",
          hour: "numeric",
          minute: "numeric",
          hour12: is12hFormat(),
        }).format(date);
      }
      const time = dateTimeFormat(locale, {
        hour: "numeric",
        minute: "numeric",
        hour12: is12hFormat(),
      }).format(date);
      const weekday = datePart(date, locale, "weekday");
      return `${weekday} ${formatDayMonth(date, locale, fmt, true)} ${time}`.trim();
    },
    // weekday + day of month + time, for lists within a known month
    fmtWeekdayDayTime(date: Date) {
      const weekday = datePart(date, this.$i18n?.locale, "weekday");
      return `${weekday} ${dateParts(date).day}, ${this.fmtHourMinute(date)}`;
    },
    fmtWeekdayTime(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        weekday: "short",
        hour: "numeric",
        minute: "numeric",
        hour12: is12hFormat(),
      }).format(date);
    },
    fmtMonthYear(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        month: "long",
        year: "numeric",
      }).format(date);
    },
    fmtMonth(date: Date, short: boolean) {
      return dateTimeFormat(this.$i18n?.locale, {
        month: short ? "short" : "long",
      }).format(date);
    },
    fmtDayMonth(date: Date) {
      const locale = this.$i18n?.locale;
      const fmt = this.dateFormat;
      if (!fmt) {
        return dateTimeFormat(locale, {
          weekday: "short",
          day: "numeric",
          month: "short",
        }).format(date);
      }
      const weekday = datePart(date, locale, "weekday");
      return `${weekday} ${formatDayMonth(date, locale, fmt)}`.trim();
    },
    fmtDayMonthYear(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        weekday: "short",
        day: "numeric",
        month: "short",
        year: "numeric",
      }).format(date);
    },
    fmtDayMonthShort(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        day: "numeric",
        month: "short",
      }).format(date);
    },
    fmtMonthNarrow(date: Date) {
      return dateTimeFormat(this.$i18n?.locale, {
        month: "narrow",
      }).format(date);
    },
    // "HH:mm – HH:mm" honoring 12h/24h preference.
    fmtTimeSlot(start: Date, durationMs: number) {
      const end = new Date(start.getTime() + durationMs);
      return `${this.fmtHourMinute(start)} – ${this.fmtHourMinute(end)}`;
    },
    fmtDurationUnit(value: number, unit = "second") {
      return new Intl.NumberFormat(this.$i18n?.locale, {
        style: "unit",
        unit,
        unitDisplay: "long",
      })
        .formatToParts(value)
        .find((part) => part.type === "unit")?.value;
    },
    fmtMoney(amout = 0, currency = CURRENCY.EUR, decimals = true, withSymbol = false) {
      const currencyDisplay = withSymbol ? "narrowSymbol" : "code";
      const digits = decimals ? undefined : 0;
      const result = new Intl.NumberFormat(this.$i18n?.locale, {
        style: "currency",
        currency,
        currencyDisplay,
        minimumFractionDigits: digits,
        maximumFractionDigits: digits,
      }).format(amout);

      return withSymbol ? result : result.replace(currency, "").trim();
    },
    fmtMoneyWithSymbol(amount: number, currency = CURRENCY.EUR) {
      return `${this.fmtMoney(amount, currency)} ${this.fmtCurrencySymbol(currency)}`;
    },
    fmtCurrencySymbol(currency = CURRENCY.EUR) {
      return CURRENCY_SYMBOLS[currency] || currency;
    },
    // older browsers have no Intl.DisplayNames
    fmtCurrencyName(currency: CURRENCY) {
      try {
        return (
          new Intl.DisplayNames(this.$i18n?.locale, { type: "currency" }).of(currency) || currency
        );
      } catch {
        return currency;
      }
    },
    // "Central European Time", empty where the browser does not know this name style
    fmtTimeZoneName(timeZone: string) {
      try {
        return (
          dateTimeFormat(this.$i18n?.locale, { timeZone, timeZoneName: "longGeneric" })
            .formatToParts(new Date())
            .find(({ type }) => type === "timeZoneName")?.value ?? ""
        );
      } catch {
        return "";
      }
    },
    fmtCountryName(country: string) {
      try {
        return new Intl.DisplayNames(this.$i18n?.locale, { type: "region" }).of(country) || country;
      } catch {
        return country;
      }
    },
    fmtPricePerKWh(
      amout = 0,
      currency = CURRENCY.EUR,
      short = false,
      withUnit = true,
      exact = false
    ) {
      const factor = this.pricePerKWhDisplayFactor(currency);
      const value = amout * factor;
      const minimumFractionDigits = 1;
      const maximumFractionDigits = exact ? 6 : this.energyPriceSubunit(currency) ? 1 : 3;
      const price = new Intl.NumberFormat(this.$i18n?.locale, {
        style: "decimal",
        minimumFractionDigits,
        maximumFractionDigits,
      }).format(value);
      if (withUnit) {
        return `${price}\u00a0${this.pricePerKWhUnit(currency, short)}`;
      }
      return price;
    },
    // "19.4 – 31.3 ct/kWh", a single price when both ends match
    fmtPriceRange(lo: number, hi: number, currency = CURRENCY.EUR, short = false) {
      if (lo === hi) return this.fmtPricePerKWh(lo, currency, short);
      return `${this.fmtPricePerKWh(lo, currency, short, false)} – ${this.fmtPricePerKWh(hi, currency, short)}`;
    },
    pricePerKWhUnit(currency = CURRENCY.EUR, short = false) {
      const unit = this.energyPriceSubunit(currency) || CURRENCY_SYMBOLS[currency] || currency;
      return `${unit}${short ? "" : "/kWh"}`;
    },
    pricePerKWhDisplayFactor(currency = CURRENCY.EUR) {
      return this.energyPriceSubunit(currency) ? 100 : 1;
    },
    fmtTimeAgo(elapsed: number) {
      const units = {
        day: DAY_MS,
        hour: HOUR_MS,
        minute: 60 * 1000,
        second: 1000,
      };

      // "Math.abs" accounts for both "past" & "future" scenarios
      for (const u in units) {
        const unitKey = u as keyof typeof units;
        if (Math.abs(elapsed) > units[unitKey] || u == "second") {
          try {
            const rtf = new Intl.RelativeTimeFormat(this.$i18n?.locale, {
              numeric: "auto",
            });
            return rtf.format(Math.round(elapsed / units[unitKey]), unitKey);
          } catch (e) {
            console.warn("fmtTimeAgo: Intl.RelativeTimeFormat not supported", e);
            return `${elapsed} ${u}s ago`;
          }
        }
      }

      return "";
    },
    fmtSocOption(soc: number, rangePerSoc?: number, distanceUnit?: string, heating?: boolean) {
      let result = heating ? this.fmtTemperature(soc) : `${this.fmtPercentage(soc)}`;
      if (rangePerSoc && distanceUnit) {
        const range = soc * rangePerSoc;
        result += ` (${this.fmtNumber(range, 0)} ${distanceUnit})`;
      }
      return result;
    },
    fmtPercentage(value: number, digits = 0, forceSign = false) {
      const sign = forceSign && value > 0 ? "+" : "";
      return `${sign}${new Intl.NumberFormat(this.$i18n?.locale, {
        style: "percent",
        minimumFractionDigits: digits,
        maximumFractionDigits: digits,
      }).format(value / 100)}`;
    },
    hasLeadingPercentageSign() {
      return ["tr", "ar"].includes(this.$i18n?.locale);
    },
    fmtTemperature(value: number) {
      // TODO: handle fahrenheit
      return this.fmtNumber(value, 1, "celsius");
    },
    fmtWeekdayByIndex(index: number, format: Intl.DateTimeFormatOptions["weekday"]) {
      // June 7, 2021 is Monday (index 1), June 6 is Sunday (index 0)
      const day = index === 0 ? 6 : 6 + index;
      return dateTimeFormat(this.$i18n?.locale, {
        weekday: format,
        timeZone: "UTC", // fixed date, no zone may shift the day
      }).format(new Date(Date.UTC(2021, 5, day)));
    },
    fmtMonthByIndex(index: number, format: Intl.DateTimeFormatOptions["month"]) {
      return dateTimeFormat(this.$i18n?.locale, {
        month: format,
        timeZone: "UTC", // fixed date, no zone may shift the month
      }).format(new Date(Date.UTC(2021, index, 1)));
    },
    getWeekdaysList(
      format: Intl.DateTimeFormatOptions["weekday"]
    ): { name: string; value: number }[] {
      return Array.from({ length: 7 }, (_, i) => {
        const value = (i + 1) % 7; // Mon=1, Tue=2, ..., Sat=6, Sun=0
        return { name: this.fmtWeekdayByIndex(value, format), value };
      });
    },
    getMonthsList(format: Intl.DateTimeFormatOptions["month"]): { name: string; value: number }[] {
      return Array.from({ length: 12 }, (_, i) => ({
        name: this.fmtMonthByIndex(i, format),
        value: i,
      }));
    },
    fmtConsecutiveRange(
      selectedIndices: number[],
      getNameFn: (transformedIndex: number) => string | undefined,
      transformFn?: (index: number) => number
    ): string {
      if (!selectedIndices || selectedIndices.length === 0) {
        return "–";
      }

      // Transform indices if needed (e.g., Sunday 0 -> 7 for weekdays)
      const workingIndices = transformFn ? selectedIndices.map(transformFn) : selectedIndices;

      // Sort the indices
      const sorted = [...workingIndices].sort((a, b) => a - b);
      let label = "";
      const max = Math.max(...sorted);

      for (let i = 0; i < sorted.length; i++) {
        const rangeStart = sorted[i];
        if (rangeStart === undefined) continue;

        label += getNameFn(rangeStart);

        let rangeEnd = rangeStart;
        let j = i;

        // Find consecutive indices
        while (j + 1 < sorted.length && sorted[j + 1] === rangeEnd + 1) {
          rangeEnd++;
          j++;
        }

        if (rangeEnd - rangeStart > 1) {
          // more than 2 consecutive items selected
          label += " – " + getNameFn(rangeEnd);
          i = j;
        } else if (rangeEnd > rangeStart) {
          // 2 consecutive items selected
          label += ", " + getNameFn(rangeEnd);
          i = j;
        }

        const current = sorted[i];
        if (current !== undefined && current < max) {
          label += ", ";
        }
      }

      return label;
    },
    fmtWeekdaysRange(selectedWeekdays: number[]): string {
      const getName = (i: number) => this.fmtWeekdayByIndex(i % 7, "short");
      const transform = (i: number) => i || 7;
      return this.fmtConsecutiveRange(selectedWeekdays, getName, transform);
    },
    fmtMonthsRange(selectedMonths: number[]): string {
      const getName = (i: number) => this.fmtMonthByIndex(i, "short");
      return this.fmtConsecutiveRange(selectedMonths, getName);
    },
    // format a HH:MM to proper formatted time
    fmtTimeStr(timeStr: string): string {
      const [hour, minute] = timeStr.split(":").map((s) => parseInt(s, 10));
      return dateTimeFormat(this.$i18n?.locale, {
        hour: "numeric",
        minute: "2-digit",
        hour12: is12hFormat(),
        timeZone: "UTC", // wall clock time without a date
      }).format(new Date(Date.UTC(2021, 0, 1, hour!, minute!)));
    },
    // format a HH:MM-HH:MM to proper formatted range
    fmtTimeRange(timeRange: string): string {
      if (!timeRange) return "";
      const parts = timeRange.split("-");
      if (parts.length !== 2) return timeRange;
      return `${this.fmtTimeStr(parts[0]!)} – ${this.fmtTimeStr(parts[1]!)}`;
    },
  },
});
