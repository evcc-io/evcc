import type { Flow, FlowSink } from "./types";

// one bucket of the overview chart
export interface ProductionBucket {
  pv: number; // metered, kWh
  flows: Flow[]; // attributed
}

// where a bucket's production went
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
