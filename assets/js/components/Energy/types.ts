import type { SourceRow } from "./mix";
export type FlowSource = "pv" | "battery" | "grid";
export type FlowSink = "home" | "battery" | "loadpoint" | "export";

export interface Flow {
  from: FlowSource;
  to: FlowSink;
  energy: number; // kWh
  cost?: number; // home and loadpoint on the period, every sink on a bucket
  pricedEnergy?: number; // kWh with a price
  pvEnergy?: number; // kWh from solar, directly or via the battery
}

// the flow chart shows loadpoints as two sinks
export type ChartSink = Exclude<FlowSink, "loadpoint"> | "charging" | "heating";

export interface ChartFlow {
  from: FlowSource;
  to: ChartSink;
  energy: number; // kWh
  cost?: number;
}

export interface FlowCost {
  import: number;
  export: number;
  importEnergy: number; // kWh with a price
  exportEnergy: number; // kWh with a price
  avgGrid: number;
}

export interface FlowCo2 {
  consumption: number; // kg, grid share to home and loadpoints
  consumptionEnergy: number; // kWh
  baseline: number; // kg
  avgCo2: number; // g/kWh
}

// one consumer or loadpoint: its sink's split per slot, scaled to its energy and priced per slot
export interface EntityFlows {
  group: "consumer" | "loadpoint";
  title: string;
  virtual?: boolean; // home minus the tracked consumers
  flows: Flow[];
}

// the flows of one bucket of the period
export interface FlowBucket {
  start: string;
  flows: Flow[];
  entities?: EntityFlows[];
}

export interface FlowResult {
  flows: Flow[];
  buckets?: FlowBucket[];
  entities?: EntityFlows[];
  cost?: FlowCost;
  co2?: FlowCo2;
}

// key of the virtual consumer: home minus the tracked consumers
export const OTHERS = "others";

export interface TariffSlot {
  start: string;
  grid?: number; // bucket average when aggregated
  gridMin?: number;
  gridMax?: number;
  feedin?: number;
  feedinMin?: number;
  feedinMax?: number;
  co2?: number;
  temperature?: number;
}

// price per chart category: bucket average with the slot range
export interface PriceBand {
  avg: (number | null)[];
  lo: (number | null)[];
  hi: (number | null)[];
  cost?: (number | null)[]; // what the category's energy cost or earned
}

export interface PriceOverlay {
  import?: PriceBand;
  feedin?: PriceBand;
}

export interface ConsumerEnergy {
  title: string;
  energy: number; // kWh
  cost?: number; // undefined without price data
}

// a single entity or a group in one hue
export enum ENTITY_CHART {
  BARS = "bars",
  PATTERN = "pattern",
}

// several entities with a color each: over time, or their shares of the period
export enum GROUP_CHART {
  BARS = "bars",
  TREEMAP = "treemap",
}

export interface TreemapTile {
  key: string; // entity title or OTHERS
  name: string;
  value: number; // kWh
  cost?: number;
  color: string;
}

// the overview card
export enum OVERVIEW_VIEW {
  OVERVIEW = "overview",
  USAGE = "usage",
  FLOW = "flow",
}

// grid card: bars and totals as energy or as money
export enum VALUE_MODE {
  ENERGY = "energy",
  CURRENCY = "currency",
}

// one Stat card, a slot named after the key renders below the number
export interface StatItem {
  key: string;
  label?: string;
  unit?: string; // kept as written, the label itself is uppercased
  number?: number; // animated, formatted with `format`
  format?: (n: number) => string;
  sub?: string;
  tooltip?: string;
  accent?: string; // text color class for the value
  pending?: boolean;
  empty?: string; // shown instead of a value
  configure?: boolean; // with a link to the tariff settings: nothing is configured yet
  selectable?: boolean; // false: not a button in a row with a chosen stat
}

// a stat whose value is on its way, `sub` set keeps the subline's place
export const pendingStat = (key: string, label: string, sub = ""): StatItem => ({
  key,
  label,
  pending: true,
  sub,
});

// a breakdown by source and the card it belongs to
export interface SourcesDetail {
  owner: string;
  title: string;
  rows: SourceRow[];
}
