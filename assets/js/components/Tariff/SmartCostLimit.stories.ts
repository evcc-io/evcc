import SmartCostLimit from "./SmartCostLimit.vue";
import { CURRENCY, SMART_COST_TYPE } from "@/types/evcc";
import type { Meta, StoryFn } from "@storybook/vue3";
import { tariff } from "./storyTariff";

export default {
  title: "Tariff/SmartCostLimit",
  component: SmartCostLimit,
} as Meta<typeof SmartCostLimit>;

const Template: StoryFn<typeof SmartCostLimit> = (args) => ({
  components: { SmartCostLimit },
  setup() {
    return { args };
  },
  template: '<SmartCostLimit v-bind="args" />',
});

const baseArgs = {
  currentLimit: 0.25,
  lastLimit: 0.25,
  smartCostType: SMART_COST_TYPE.PRICE_FORECAST,
  currency: CURRENCY.EUR,
  loadpointId: "1",
  isLoadpoint: true,
  possible: true,
  tariff: tariff(0.15, 0.4),
};

export const Price = Template.bind({});
Price.args = baseArgs;

export const LimitOff = Template.bind({});
LimitOff.args = { ...baseArgs, currentLimit: null };
