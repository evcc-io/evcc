import Sponsor from "./Sponsor.vue";
import type { Meta, StoryFn } from "@storybook/vue3";
import { DAY_MS } from "@/utils/time";

export default {
  title: "Savings/Sponsor",
  component: Sponsor,
  parameters: {
    layout: "centered",
  },
  argTypes: {
    name: {
      control: "text",
      description: "Sponsor name (use 'trial' for trial state)",
    },
    expiresAt: {
      control: "text",
      description: "When the sponsorship expires (ISO date string)",
    },
    expiresSoon: {
      control: "boolean",
      description: "Whether the sponsorship is expiring soon",
    },
    token: {
      control: "text",
      description: "Sponsor token (optional)",
    },
  },
} as Meta<typeof Sponsor>;

// Template for rendering the component
const Template: StoryFn<typeof Sponsor> = (args) => ({
  components: { Sponsor },
  setup() {
    return { args };
  },
  template: '<Sponsor v-bind="args" />',
});

// Create stories for each variant
export const NoSponsor = Template.bind({});
NoSponsor.args = {};

export const Trial = Template.bind({});
Trial.args = {
  status: { name: "trial" },
};

export const IndividualSponsor = Template.bind({});
IndividualSponsor.args = {
  status: { name: "naltatis" },
};

export const HardwareDevice = Template.bind({});
HardwareDevice.args = {
  status: { name: "Victron Energy", hardware: true },
};

// Add an extra story showing the expiring state
export const ExpiringSponsor = Template.bind({});
ExpiringSponsor.args = {
  status: {
    name: "naltatis",
    expiresSoon: true,
    expiresAt: new Date(Date.now() + 7 * DAY_MS).toISOString(), // 7 days from now
  },
};
