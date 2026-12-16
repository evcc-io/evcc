import { SLOT_MS } from "@/utils/time";
import type { HistorySeries } from "./GroupChart.vue";

// average power in W of a slot's energy in kWh
export const slotWatts = (kWh: number) => (kWh * 1000 * 36e5) / SLOT_MS;

interface EnergySum {
  energy: number;
  returnEnergy: number;
}

export function sumSlots(
  series: HistorySeries[],
  from: number,
  to: number,
  focused: number | null = null
) {
  const totals = new Map<number, EnergySum>();
  const slots = new Set<number>();
  let energy = 0;
  let returnEnergy = 0;
  let cost: number | undefined;
  let returnCost: number | undefined;
  let priced = 0;
  let returnPriced = 0;
  series.forEach((s, i) => {
    const key = s.paletteIndex ?? i;
    if (focused !== null && key !== focused) return;
    for (const slot of s.data) {
      const start = Date.parse(slot.start);
      if (!(start >= from && start < to)) continue;
      // The usage chart splits consumption across two series with the same index.
      const sum = totals.get(key) ?? { energy: 0, returnEnergy: 0 };
      sum.energy += slot.energy;
      sum.returnEnergy += slot.returnEnergy;
      totals.set(key, sum);
      slots.add(start);
      energy += slot.energy;
      returnEnergy += slot.returnEnergy;
      if (slot.cost != null) {
        cost = (cost ?? 0) + slot.cost;
        priced += slot.pricedEnergy ?? 0;
      }
      if (slot.returnCost != null) {
        returnCost = (returnCost ?? 0) + slot.returnCost;
        returnPriced += slot.pricedReturnEnergy ?? 0;
      }
    }
  });
  return {
    totals,
    energy,
    count: slots.size,
    partialCost:
      (cost != null && energy > priced + 1e-6) ||
      (returnCost != null && returnEnergy > returnPriced + 1e-6),
    cost,
    returnCost,
    price: priced && cost != null ? cost / priced : undefined,
    returnPrice: returnPriced && returnCost != null ? returnCost / returnPriced : undefined,
  };
}

// ECharts exposes the displayed power for a quarter, but energy for longer periods.
export function tooltipTotals(
  params: { seriesId: string; value: number | null }[],
  factor: number
) {
  const totals = new Map<number, EnergySum>();
  for (const p of params) {
    const match = /^entity-(\d+)-\d+-(energy|returnEnergy)$/.exec(p.seriesId || "");
    if (!match) continue;
    const index = Number(match[1]);
    const sum = totals.get(index) ?? { energy: 0, returnEnergy: 0 };
    const value = Math.abs(p.value ?? 0) / factor;
    if (match[2] === "energy") sum.energy += value;
    else sum.returnEnergy += value;
    totals.set(index, sum);
  }
  return totals;
}
