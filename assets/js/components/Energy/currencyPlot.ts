// signed cash flow for currency bars. Costs sit above zero, feed-in and other
// credits below. Other groups plot costs below zero and flip up when the chart
// has only costs.
export function currencyPlotValue(
  group: string,
  direction: "energy" | "returnEnergy",
  slot: { cost?: number; returnCost?: number }
): number | undefined {
  if (direction === "energy") {
    if (slot.cost == null) return undefined;
    if (group === "grid") return slot.cost;
    return -slot.cost;
  }
  if (slot.returnCost == null) return undefined;
  if (group === "meter") return slot.returnCost;
  return -slot.returnCost;
}

// a chart that only has credits or only costs reads as positive bars
export function currencyDisplaySign(pos: number, neg: number): 1 | -1 {
  return pos === 0 && neg > 0 ? -1 : 1;
}

type CurrencySlot = { cost?: number; returnCost?: number };

// same flip the bar chart applies, so legends and stats keep the bar sign
export function currencyChartSign(group: string, series: { data: CurrencySlot[] }[]): 1 | -1 {
  let pos = 0;
  let neg = 0;
  for (const s of series) {
    for (const slot of s.data) {
      for (const direction of ["energy", "returnEnergy"] as const) {
        const value = currencyPlotValue(group, direction, slot) ?? 0;
        if (value > 0) pos += value;
        else neg -= value;
      }
    }
  }
  return currencyDisplaySign(pos, neg);
}

export function currencySeriesValue(group: string, data: CurrencySlot[], sign: 1 | -1): number {
  return data.reduce((acc, slot) => {
    const up = currencyPlotValue(group, "energy", slot) ?? 0;
    const down = currencyPlotValue(group, "returnEnergy", slot) ?? 0;
    return acc + (up + down) * sign;
  }, 0);
}

export function currencyDirectionValue(
  group: string,
  direction: "energy" | "returnEnergy",
  data: CurrencySlot[],
  sign: 1 | -1
): number {
  return data.reduce(
    (acc, slot) => acc + (currencyPlotValue(group, direction, slot) ?? 0) * sign,
    0
  );
}
