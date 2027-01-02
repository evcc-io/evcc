import BatteryFill from "./BatteryFill.vue";
import colors, { batteryColor } from "@/colors";
import { BATTERY_MODE } from "@/types/evcc";
import type { Meta, StoryFn } from "@storybook/vue3";

export default {
  title: "Battery/BatteryFill",
  component: BatteryFill,
  parameters: {
    layout: "centered",
  },
  argTypes: {
    soc: { control: { type: "range", min: 0, max: 100 } },
    pvShare: { control: { type: "range", min: 0, max: 1, step: 0.01 } },
    color: { control: "inline-radio", options: colors.batteryPalette },
    power: { control: "number", description: "W, + discharging / - charging" },
    mode: { control: "inline-radio", options: Object.values(BATTERY_MODE) },
  },
} as Meta<typeof BatteryFill>;

const Template: StoryFn<typeof BatteryFill> = (args) => ({
  components: { BatteryFill },
  setup() {
    return { args };
  },
  template: '<div style="height: 120px"><BatteryFill v-bind="args" /></div>',
});

export const Mixed = Template.bind({});
Mixed.args = { soc: 76, pvShare: 0.64, color: batteryColor(0), power: -800 };

export const SolarOnly = Template.bind({});
SolarOnly.args = { soc: 100, pvShare: 1, color: batteryColor(0), power: 0 };

export const GridOnly = Template.bind({});
GridOnly.args = { soc: 100, pvShare: 0, color: batteryColor(0), power: 0 };

export const SocOnly = Template.bind({});
SocOnly.args = { soc: 55, color: batteryColor(0), power: 300 };

export const Empty = Template.bind({});
Empty.args = { soc: 0, pvShare: 0.64, color: batteryColor(0), power: -600 };

const scenarios = [
  { label: "idle", power: 0, mode: undefined },
  { label: "charging", power: -800, mode: undefined },
  { label: "discharging", power: 800, mode: undefined },
  { label: "holddischarge", power: 0, mode: BATTERY_MODE.HOLDDISCHARGE },
  { label: "holdcharge", power: 0, mode: BATTERY_MODE.HOLDCHARGE },
  { label: "charge", power: -800, mode: BATTERY_MODE.CHARGE },
];

export const AllStates = () => ({
  components: { BatteryFill },
  setup() {
    return { scenarios, color: batteryColor(0) };
  },
  template: `
    <div style="display: grid; grid-template-columns: repeat(3, 1fr); gap: 24px;">
      <div v-for="s in scenarios" :key="s.label" style="display: flex; flex-direction: column; align-items: center; gap: 8px;">
        <div style="height: 120px">
          <BatteryFill :soc="60" :pvShare="0.64" :color="color" :power="s.power" :mode="s.mode" />
        </div>
        <small style="font-family: monospace; color: #666; font-size: 12px;">{{ s.label }}</small>
      </div>
    </div>
  `,
});
