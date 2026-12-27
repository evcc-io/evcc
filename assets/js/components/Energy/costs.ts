import { flowCost, productionCost } from "./overview";
import { entityFlows } from "./mix";
import { OTHERS, type EntityFlows, type FlowBucket } from "./types";
import type { HistorySeries, HistorySlot } from "./GroupChart.vue";

function bucketAt(buckets: FlowBucket[] | undefined, start: string): FlowBucket | undefined {
  const t = Date.parse(start);
  return buckets?.find((b) => Date.parse(b.start) === t);
}

function entityCost(
  entities: EntityFlows[] | undefined,
  group: EntityFlows["group"],
  title: string
) {
  return entityFlows(entities, group, title).reduce((acc, f) => acc + (f.cost ?? 0), 0);
}

function slotEnergy(series: HistorySeries[], start: string, key: "energy" | "returnEnergy") {
  const t = Date.parse(start);
  return series.reduce((acc, s) => {
    const slot = s.data.find((item) => Date.parse(item.start) === t);
    return acc + (slot?.[key] ?? 0);
  }, 0);
}

function share(part: number, total: number, amount: number) {
  return total ? (amount * part) / total : 0;
}

// slot costs of the remaining charts: consumers and loadpoints from their own
// bucket flows, production and batteries from the group flows split by energy
export function attachCosts(
  series: HistorySeries[],
  buckets: FlowBucket[] | undefined
): HistorySeries[] {
  if (!buckets?.length) return series;
  const pv = series.filter((s) => s.group === "pv");
  const batteries = series.filter((s) => s.group === "battery");
  return series.map((s) => {
    if (s.group === "grid" || s.group === "forecast" || s.group === "meter") return s;
    return {
      ...s,
      data: s.data.map((slot) => ({ ...slot, ...slotCost(s, slot, pv, batteries, buckets) })),
    };
  });
}

function slotCost(
  series: HistorySeries,
  slot: HistorySlot,
  pv: HistorySeries[],
  batteries: HistorySeries[],
  buckets: FlowBucket[]
): Pick<HistorySlot, "cost" | "returnCost"> {
  const bucket = bucketAt(buckets, slot.start);
  if (!bucket) return {};
  if (series.group === "loadpoint" || series.group === "consumer") {
    const title = series.virtual ? OTHERS : series.title;
    return { cost: entityCost(bucket.entities, series.group, title) };
  }
  if (series.group === "pv") {
    const total = slotEnergy(pv, slot.start, "energy");
    const money = productionCost({ pv: total, flows: bucket.flows });
    const value = money.directUse + money.batteryCharge + money.export;
    return { cost: share(slot.energy, total, value) };
  }
  if (series.group === "battery") {
    const charged = slotEnergy(batteries, slot.start, "energy");
    const discharged = slotEnergy(batteries, slot.start, "returnEnergy");
    return {
      cost: share(
        slot.energy,
        charged,
        flowCost(bucket.flows, (f) => f.to === "battery")
      ),
      returnCost: share(
        slot.returnEnergy,
        discharged,
        flowCost(bucket.flows, (f) => f.from === "battery")
      ),
    };
  }
  if (series.group === "home") {
    return { cost: entityCost(bucket.entities, "consumer", OTHERS) };
  }
  return {};
}

export function othersCost(buckets: FlowBucket[] | undefined, start: string): number | undefined {
  const bucket = bucketAt(buckets, start);
  if (!bucket) return undefined;
  return entityCost(bucket.entities, "consumer", OTHERS);
}

export function seriesCost(
  series: HistorySeries,
  key: "cost" | "returnCost" = "cost"
): number | undefined {
  if (!series.data.some((slot) => slot[key] != null)) return undefined;
  return series.data.reduce((acc, slot) => acc + (slot[key] ?? 0), 0);
}
