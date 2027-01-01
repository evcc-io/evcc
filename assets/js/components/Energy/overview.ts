import type { Flow, FlowSink } from "./types";

export interface ProductionBucket {
  pv: number; // metered, kWh
  flows: Flow[]; // attributed
}

export interface ProductionSplit {
  directUse: number;
  batteryCharge: number;
  export: number;
}

// Export and battery charge are what the attribution sent there from production,
// the rest was used directly. The three add up to the metered production.
export function productionSplit({ pv, flows }: ProductionBucket): ProductionSplit {
  const solar = (to: FlowSink) =>
    flows.filter((f) => f.from === "pv" && f.to === to).reduce((acc, f) => acc + f.energy, 0);
  const exported = Math.min(pv, solar("export"));
  const batteryCharge = Math.min(pv - exported, solar("battery"));
  return { directUse: pv - exported - batteryCharge, batteryCharge, export: exported };
}

export interface ProductionCost {
  directUse: number;
  batteryCharge: number;
  export: number;
}

// the same split in money: each solar flow keeps the share of its cost that the
// energy split kept. Direct use is what reached home and loadpoints, leftover
// production stays unpriced
export function productionCost({ pv, flows }: ProductionBucket): ProductionCost {
  const solar = (to: FlowSink) => flows.filter((f) => f.from === "pv" && f.to === to);
  const energy = (to: FlowSink) => solar(to).reduce((acc, f) => acc + f.energy, 0);
  const cost = (to: FlowSink) => solar(to).reduce((acc, f) => acc + (f.cost ?? 0), 0);
  const share = (to: FlowSink, kept: number) => {
    const total = energy(to);
    return total > 0 ? cost(to) * (kept / total) : 0;
  };
  const split = productionSplit({ pv, flows });
  return {
    directUse: cost("home") + cost("loadpoint"),
    batteryCharge: share("battery", split.batteryCharge),
    export: share("export", split.export),
  };
}

export function flowCost(flows: Flow[], match: (f: Flow) => boolean): number {
  return flows.filter(match).reduce((acc, f) => acc + (f.cost ?? 0), 0);
}

// undefined when none of the matched flows has a price, so unpriced energy is not free
export function pricedFlowCost(flows: Flow[], match: (f: Flow) => boolean): number | undefined {
  const matched = flows.filter(match);
  if (!matched.some((f) => f.pricedEnergy)) return undefined;
  return flowCost(matched, () => true);
}

export function hasPricedFlow(flows: Flow[], match: (f: Flow) => boolean = () => true): boolean {
  return flows.some((f) => match(f) && !!f.pricedEnergy);
}
