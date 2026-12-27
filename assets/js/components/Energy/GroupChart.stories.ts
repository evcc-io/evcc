import GroupChart from "./GroupChart.vue";
import { groupColor } from "./groups";
import { PERIODS } from "../Sessions/types";
import { CURRENCY } from "@/types/evcc";
import { fromParts } from "@/utils/time";
import type { Meta, StoryFn } from "@storybook/vue3";

export default {
  title: "Energy/GroupChart",
  component: GroupChart,
} as Meta<typeof GroupChart>;

interface Args {
  currency?: CURRENCY;
  minPrice?: number;
  maxPrice?: number;
}

const from = new Date(2026, 0, 1);
const to = new Date(2027, 0, 1);
const months = Array.from({ length: 12 }, (_, i) => i);

// a year of grid import, high in winter
const series = [
  {
    title: "Grid",
    group: "grid",
    data: months.map((i) => ({
      start: new Date(2026, i, 1).toISOString(),
      end: new Date(2026, i + 1, 1).toISOString(),
      energy: 250 + 200 * Math.cos((i / 12) * 2 * Math.PI),
      returnEnergy: 0,
    })),
  },
];

const Template: StoryFn<Args> = (args) => ({
  components: { GroupChart },
  setup() {
    return { args, series, from, to, period: PERIODS.YEAR, color: groupColor("grid") };
  },
  computed: {
    prices() {
      const { minPrice, maxPrice } = args;
      if (minPrice === undefined || maxPrice === undefined) return null;
      const avg = months.map((i) => minPrice + ((maxPrice - minPrice) * i) / 11);
      return { import: { avg, lo: avg, hi: avg } };
    },
  },
  // the border marks the chart's own box, long panel labels grow out of it
  template: `
    <div class="p-4">
      <GroupChart class="border" group="grid" singleValue :color="color" :series="series" :period="period"
        :from="from" :to="to" :prices="prices" :currency="args.currency" />
    </div>
  `,
});

// the reference for the plot's edges, they must not move with a panel below the bars
export const Default = Template.bind({});
Default.args = {};

export const PricePanel = Template.bind({});
PricePanel.args = { currency: CURRENCY.EUR, minPrice: 0.284, maxPrice: 0.521 };

// a currency without subunit shows three decimals, the labels grow out of the chart
export const PricePanelLongLabels = Template.bind({});
PricePanelLongLabels.args = { currency: CURRENCY.CZK, minPrice: 14.123, maxPrice: 27.345 };

// a day in 15 minute slots with a two-stage price, cheap at night
const dayFrom = fromParts(2026, 11, 1);
const dayTo = fromParts(2026, 11, 2);
const slots = Array.from({ length: 96 }, (_, i) => i);
const daySeries = [
  {
    title: "Grid",
    group: "grid",
    data: slots.map((i) => ({
      start: fromParts(2026, 11, 1, 0, i * 15).toISOString(),
      end: fromParts(2026, 11, 1, 0, (i + 1) * 15).toISOString(),
      energy: 0.15 + 0.1 * Math.sin((i / 96) * 4 * Math.PI) ** 2,
      returnEnergy: 0,
    })),
  },
];

export const PricePanelDay: StoryFn<Args> = (args) => ({
  components: { GroupChart },
  setup() {
    const avg = slots.map((i) => (i < 24 || i >= 88 ? 0.1916 : 0.2916));
    const prices = { import: { avg, lo: avg, hi: avg } };
    return {
      args,
      prices,
      series: daySeries,
      from: dayFrom,
      to: dayTo,
      period: PERIODS.DAY,
      color: groupColor("grid"),
    };
  },
  template: `
    <div class="p-4">
      <GroupChart class="border" group="grid" singleValue :color="color" :series="series" :period="period"
        :from="from" :to="to" :prices="prices" :currency="args.currency" />
    </div>
  `,
});
PricePanelDay.args = { currency: CURRENCY.EUR };

// a year of grid import and export as money, including a negative import price in spring
const currencySeries = [
  {
    title: "Grid",
    group: "grid",
    data: months.map((i) => {
      const energy = 250 + 200 * Math.cos((i / 12) * 2 * Math.PI);
      const returnEnergy = 40 + 80 * Math.sin((i / 12) * 2 * Math.PI) ** 2;
      const price = i >= 2 && i <= 4 ? -0.05 : 0.28;
      return {
        start: new Date(2026, i, 1).toISOString(),
        end: new Date(2026, i + 1, 1).toISOString(),
        energy,
        returnEnergy,
        cost: energy * price,
        pricedEnergy: energy,
        returnCost: returnEnergy * 0.08,
        pricedReturnEnergy: returnEnergy,
      };
    }),
  },
];

export const CurrencyBars: StoryFn<Args> = (args) => ({
  components: { GroupChart },
  setup() {
    const avg = months.map((i) => (i >= 2 && i <= 4 ? -0.05 : 0.28));
    const feedin = months.map(() => 0.08);
    const cost = currencySeries[0]!.data.map((slot) => slot.cost ?? null);
    const revenue = currencySeries[0]!.data.map((slot) => slot.returnCost ?? null);
    return {
      args,
      series: currencySeries,
      from,
      to,
      period: PERIODS.YEAR,
      color: groupColor("grid"),
      prices: {
        import: { avg, lo: avg, hi: avg, cost },
        feedin: { avg: feedin, lo: feedin, hi: feedin, cost: revenue },
      },
    };
  },
  template: `
    <div class="p-4">
      <GroupChart class="border" group="grid" :color="color" :series="series" :period="period"
        :from="from" :to="to" :prices="prices" :currency="args.currency" currency-mode
        upper-label="Export" lower-label="Import" />
    </div>
  `,
});
CurrencyBars.args = { currency: CURRENCY.EUR };
