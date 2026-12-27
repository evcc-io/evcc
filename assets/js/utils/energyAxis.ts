import { POWER_UNIT } from "../mixins/formatter";

export interface AxisScale {
  // below 1000 base units the axis shows the base unit (W, g) instead of the kilo unit
  small: boolean;
  digits: number;
  // nice-ceiled axis limit in base units
  limit: number;
}

export interface EnergyAxisScale {
  unit: POWER_UNIT.W | POWER_UNIT.KW;
  digits: number;
  // nice-ceiled axis limit in W(h)
  limit: number;
}

// Round up to a nice number (1/2/3/4/6/8 × 10^n).
export function niceCeil(v: number): number {
  if (v <= 0) return 0;
  const mag = Math.pow(10, Math.floor(Math.log10(v)));
  const r = v / mag;
  const n = r <= 1 ? 1 : r <= 2 ? 2 : r <= 3 ? 3 : r <= 4 ? 4 : r <= 6 ? 6 : r <= 8 ? 8 : 10;
  return n * mag;
}

// Shared y-axis scale for kilo-stepped units (kW, kWh, kg). Takes the data
// peak in base units: peaks below 1000 switch to the base unit with the axis
// floored at 1000 for stable context (zero data falls here too); kilo limits
// up to 3 get one decimal to avoid duplicate integer ticks.
export function axisScale(peak: number): AxisScale {
  const small = peak < 1000;
  const limit = small ? Math.max(niceCeil(peak), 1000) : niceCeil(peak);
  return { small, digits: !small && limit <= 3000 ? 1 : 0, limit };
}

export function energyAxisScale(peak: number): EnergyAxisScale {
  const { small, digits, limit } = axisScale(peak);
  return { unit: small ? POWER_UNIT.W : POWER_UNIT.KW, digits, limit };
}

// money bars: nice ceiling, cents below 1 so a cheap day still has a readable scale
export function moneyAxisLimit(peak: number): number {
  if (peak <= 0) return 1;
  if (peak < 1) return niceCeil(peak * 100) / 100;
  return niceCeil(peak);
}

// echarts nice interval: 1, 2, 3, 5 × 10^n
export function niceInterval(span: number, split = 3): number {
  if (span <= 0) return 1;
  const raw = span / split;
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const f = raw / mag;
  const n = f < 1.5 ? 1 : f < 2.5 ? 2 : f < 4 ? 3 : f < 7 ? 5 : 10;
  return n * mag;
}

// bidirectional auto range, matching the ticks echarts would pick for the same peaks
export function autoRangeExtent(pos: number, neg: number, split = 3): { min: number; max: number } {
  const hi = Math.max(pos, 0);
  const lo = -Math.max(neg, 0);
  if (hi === 0 && lo === 0) return { min: 0, max: 1 };
  const interval = niceInterval(hi - lo, split);
  const min = lo < 0 ? Math.floor(lo / interval + 1e-12) * interval : 0;
  const max = hi > 0 ? Math.ceil(hi / interval - 1e-12) * interval : 0;
  return { min, max };
}

// keep the reference range's zero line, grow the money range until both sides fit
export function alignRangeToZero(
  pos: number,
  neg: number,
  ref: { min: number; max: number }
): { min: number; max: number } {
  if (ref.max <= 0 && ref.min >= 0) return autoRangeExtent(pos, neg);
  if (ref.max <= 0) return { min: -moneyAxisLimit(neg), max: pos > 0 ? moneyAxisLimit(pos) : 0 };
  if (ref.min >= 0)
    return {
      min: neg > 0 ? -moneyAxisLimit(neg) : 0,
      max: pos > 0 ? moneyAxisLimit(pos) : 0,
    };
  const ratio = ref.max / -ref.min;
  const max = moneyAxisLimit(Math.max(pos, neg * ratio));
  return { min: Math.round((-(max * -ref.min) / ref.max) * 1e12) / 1e12, max };
}
