import SmartFeedInPriority from "./SmartFeedInPriority.vue";
import { CURRENCY } from "@/types/evcc";
import type { Meta, StoryFn } from "@storybook/vue3";
import { tariff } from "./storyTariff";

export default {
  title: "Tariff/SmartFeedInPriority",
  component: SmartFeedInPriority,
} as Meta<typeof SmartFeedInPriority>;

const Template: StoryFn<typeof SmartFeedInPriority> = (args) => ({
  components: { SmartFeedInPriority },
  setup() {
    return { args };
  },
  template: '<SmartFeedInPriority v-bind="args" />',
});

const baseArgs = {
  currentLimit: 0.08,
  lastLimit: 0.08,
  currency: CURRENCY.EUR,
  loadpointId: "1",
  isLoadpoint: true,
  possible: true,
  tariff: tariff(0.02, 0.14),
};

export const Paused = Template.bind({});
Paused.args = baseArgs;

export const AlwaysCharge = Template.bind({});
AlwaysCharge.args = { ...baseArgs, alwaysChargeActive: true };

export const Heating = Template.bind({});
Heating.args = { ...baseArgs, heating: true };

export const AlwaysHeat = Template.bind({});
AlwaysHeat.args = { ...baseArgs, alwaysChargeActive: true, heating: true };

export const LimitOff = Template.bind({});
LimitOff.args = { ...baseArgs, currentLimit: null };
