import BatteryStatusCards from "./BatteryStatusCards.vue";
import type { Battery, BatteryMeter } from "@/types/evcc";
import type { Meta, StoryFn } from "@storybook/vue3";

export default {
  title: "Battery/BatteryStatusCards",
  component: BatteryStatusCards,
  parameters: {
    layout: "fullscreen",
  },
} as Meta<typeof BatteryStatusCards>;

// page container and pull-out as in the battery view
const Template: StoryFn<typeof BatteryStatusCards> = (args) => ({
  components: { BatteryStatusCards },
  setup() {
    return { args };
  },
  template: `<div class="container px-4 py-4">
    <BatteryStatusCards class="box-pull-out" v-bind="args" />
  </div>`,
});

function device(overrides: Partial<BatteryMeter>): BatteryMeter {
  return { power: 0, soc: 50, controllable: false, capacity: 10, ...overrides };
}

function battery(devices: BatteryMeter[], forecast?: Battery["forecast"]): Battery {
  return {
    power: devices.reduce((s, d) => s + d.power, 0),
    capacity: devices.reduce((s, d) => s + d.capacity, 0),
    soc: 50,
    devices,
    forecast,
  };
}

export const Single = Template.bind({});
Single.args = {
  battery: battery([device({ title: "Sungrow", soc: 76, power: 800, capacity: 13.5 })]),
};

// long title on one device illustrates the name label's overflow/ellipsis behavior
export const Multiple = Template.bind({});
Multiple.args = {
  battery: {
    ...battery([
      device({
        title: "Sungrow",
        soc: 76,
        power: 800,
        capacity: 13.5,
        controllable: true,
        suggestion: { action: "holddischarge", actionable: true },
      }),
      device({
        title: "Anker SOLIX X1 Home Energy Storage System Extended Pro Max",
        soc: 40,
        power: -1200,
        capacity: 7.5,
        controllable: true,
        suggestion: { action: "normal", actionable: true },
      }),
    ]),
    soc: 63,
  },
};

// single battery: optimizer gets its own card, showing suggestion + high + low
export const WithForecast = Template.bind({});
WithForecast.args = {
  battery: battery(
    [
      device({
        title: "Battery",
        soc: 62,
        power: 900,
        capacity: 10,
        controllable: true,
        suggestion: { action: "charge", actionable: true },
      }),
    ],
    {
      highest: { soc: 100, time: "2026-07-01T16:30:00+02:00" },
      lowest: { soc: 12, time: "2026-07-02T06:00:00+02:00" },
    }
  ),
};

// forecast is a site-aggregate value, so it lands on the combined card
export const MultipleWithForecast = Template.bind({});
MultipleWithForecast.args = {
  battery: {
    ...battery(
      [
        device({ title: "Sungrow", soc: 76, power: 800, capacity: 13.5, controllable: true }),
        device({ title: "Anker", soc: 40, power: -1200, capacity: 7.5 }),
      ],
      {
        highest: { soc: 100, time: "2026-07-01T16:30:00+02:00" },
        lowest: { soc: 15, time: "2026-07-02T05:00:00+02:00" },
      }
    ),
    soc: 63,
  },
};

export const SocOnly = Template.bind({});
SocOnly.args = {
  battery: battery([device({ title: "Battery", soc: 55, power: 300, capacity: 0 })]),
};

// stored energy values are site-wide: a single battery shows them itself, several
// batteries only on the combined card
const values = { pvShare: 0.64, price: 0.213, co2: 380 };
const single = Single.args.battery!;
const singleForecast = WithForecast.args.battery!;
const multiple = Multiple.args.battery!;
const multipleForecast = MultipleWithForecast.args.battery!;
const three: Battery = {
  ...battery([
    device({ title: "Sungrow", soc: 76, power: 800, capacity: 13.5 }),
    device({ title: "Anker", soc: 40, power: -1200, capacity: 7.5 }),
    device({ title: "BYD", soc: 55, power: 0, capacity: 0, id: 3 }),
  ]),
  soc: 61,
};

const Gallery = (variants: { caption: string; args: object }[]) => () => ({
  components: { BatteryStatusCards },
  setup() {
    return { variants };
  },
  template: `<div class="container px-4 py-4 d-flex flex-column gap-4">
    <div v-for="v in variants" :key="v.caption">
      <div class="small text-muted mb-1">{{ v.caption }}</div>
      <BatteryStatusCards class="box-pull-out" v-bind="v.args" />
    </div>
  </div>`,
});

export const StoredEnergySingle = Gallery([
  { caption: "all values", args: { battery: { ...single, ...values } } },
  { caption: "with optimizer card", args: { battery: { ...singleForecast, ...values } } },
  { caption: "no price or CO₂ data", args: { battery: { ...single, pvShare: 0.64 } } },
  { caption: "capacity missing", args: { battery: { ...SocOnly.args.battery!, ...values } } },
  { caption: "empty stock, no values", args: { battery: single } },
]);

export const StoredEnergyMultiple = Gallery([
  { caption: "all values", args: { battery: { ...multiple, ...values } } },
  { caption: "with forecast", args: { battery: { ...multipleForecast, ...values } } },
  { caption: "no price or CO₂ data", args: { battery: { ...multiple, pvShare: 0.64 } } },
  {
    caption: "three batteries, one without capacity",
    args: { battery: { ...three, ...values } },
  },
  { caption: "empty stock, no values", args: { battery: multiple } },
]);
