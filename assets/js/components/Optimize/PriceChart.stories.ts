import PriceChart from "./PriceChart.vue";
import Card from "../Helper/Card.vue";
import type { Meta, StoryFn } from "@storybook/vue3";
import { CURRENCY } from "@/types/evcc";
import { evopt, home, timestamps } from "./stories.fixture";

export default {
  title: "Optimize/PriceChart",
  component: PriceChart,
  parameters: {
    layout: "padded",
  },
} as Meta<typeof PriceChart>;

const Template: StoryFn<typeof PriceChart> = (args) => ({
  components: { PriceChart, Card },
  setup() {
    return { args };
  },
  template: `<div class="container px-0"><Card edge-to-edge class="box-pull-out"><PriceChart v-bind="args" /></Card></div>`,
});

export const Default = Template.bind({});
Default.args = { evopt: evopt([home]), timestamp: timestamps[0], currency: CURRENCY.EUR };
