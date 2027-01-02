import type { Meta, StoryFn } from "@storybook/vue3";
import Energyflow from "./Energyflow.vue";
import { CURRENCY, type BatteryForecast, type BatteryMeter } from "@/types/evcc";

export default {
  title: "Energyflow/Energyflow",
  component: Energyflow,
} as Meta<typeof Energyflow>;

const Template: StoryFn<typeof Energyflow> = (args) => ({
  components: { Energyflow },
  setup() {
    return { args };
  },
  template: '<Energyflow v-bind="args" />',
});

export const GridAndPV = Template.bind({});
GridAndPV.args = {
  gridConfigured: true,
  pvConfigured: true,
  pvPower: 7300,
  gridPower: -2300,
  homePower: 800,
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 1000,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "2",
      icon: "bike",
      charging: true,
      displayTitle: "Garage",
      chargePower: 1000,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "3",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 2200,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
  tariffGrid: 0.25,
  tariffFeedIn: 0.08,
  smartCostType: "price",
  currency: CURRENCY.EUR,
  pv: [{ power: 5000 }, { power: 2300 }],
  forecast: {
    solar: {
      days: [{ ts: Math.floor(Date.now() / 1000), energy: 1000, complete: true }],
    },
  },
};

export const MixedGroupUnits = Template.bind({});
MixedGroupUnits.args = {
  gridConfigured: true,
  pvConfigured: true,
  pvPower: 6200,
  gridPower: -1500,
  homePower: 730,
  consumers: [
    { title: "Fridge", icon: "cooler", power: 40 },
    { title: "Server", icon: "compute", power: 85 },
    { title: "Dehumidifier", icon: "airpurifier", power: 320 },
  ],
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 3970,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
};

export const LoadpointCharging = Template.bind({});
LoadpointCharging.args = {
  gridConfigured: true,
  pvConfigured: true,
  pvPower: 0,
  gridPower: 4200,
  homePower: 800,
  loadpoints: [
    {
      id: "1",
      icon: "heatpump",
      displayTitle: "Heizung",
      charging: false,
      chargePower: 600,
      vehicleSoc: 61.4,
      chargerFeatureHeating: true,
    },
    {
      id: "2",
      icon: "car",
      displayTitle: "blue Honda",
      charging: true,
      chargePower: 2800,
      vehicleSoc: 42,
      chargerFeatureHeating: false,
    },
    {
      id: "3",
      icon: "car",
      displayTitle: "white Lotus",
      charging: false,
      chargePower: 0,
      vehicleSoc: 0,
      chargerFeatureHeating: false,
    },
  ],
  tariffGrid: 0.25,
  currency: CURRENCY.EUR,
  pv: [],
};

function hoursFromNow(h: number): string {
  return new Date(Date.now() + h * 60 * 60 * 1000).toISOString();
}

const batteryBase = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  homePower: 800,
};

const bat = (
  power: number,
  soc: number,
  forecast: BatteryForecast,
  devices: BatteryMeter[] = []
) => ({
  power,
  soc,
  capacity: 10,
  devices,
  forecast,
});

const dev = (title: string, power: number, soc: number) => ({
  title,
  power,
  soc,
  capacity: 10,
  controllable: true,
});

export const BatteryForecastDischarging = Template.bind({});
BatteryForecastDischarging.args = {
  ...batteryBase,
  gridPower: 500,
  homePower: 1800,
  battery: bat(1300, 62, { lowest: { soc: 0, time: hoursFromNow(0.4), limit: true } }),
};

export const BatteryForecastCharging = Template.bind({});
BatteryForecastCharging.args = {
  ...batteryBase,
  pvPower: 6000,
  gridPower: -1000,
  battery: bat(-4200, 45, { highest: { soc: 100, time: hoursFromNow(2.5), limit: true } }),
};

export const BatteryForecastBoth = Template.bind({});
BatteryForecastBoth.args = {
  ...batteryBase,
  pvPower: 3000,
  gridPower: -500,
  battery: bat(-1700, 70, {
    highest: { soc: 100, time: hoursFromNow(2), limit: true },
    lowest: { soc: 0, time: hoursFromNow(36), limit: true },
  }),
};

export const BatteryForecastSocExtremes = Template.bind({});
BatteryForecastSocExtremes.args = {
  ...batteryBase,
  gridPower: 200,
  homePower: 1500,
  battery: bat(1300, 95, {
    highest: { soc: 100, time: hoursFromNow(20), limit: true },
    lowest: { soc: 34, time: hoursFromNow(8) },
  }),
};

export const BatteryForecastMulti = Template.bind({});
BatteryForecastMulti.args = {
  ...batteryBase,
  pvPower: 8000,
  gridPower: -1000,
  homePower: 1000,
  battery: bat(-6000, 40, { highest: { soc: 100, time: hoursFromNow(26), limit: true } }, [
    dev("Powerwall", -3500, 35),
    dev("BYD", -2500, 47),
  ]),
};

export const BatteryForecastGridChargeLimit = Template.bind({});
BatteryForecastGridChargeLimit.args = {
  ...batteryBase,
  pvPower: 5000,
  gridPower: -500,
  batteryGridChargeLimit: 0.15,
  smartCostType: "price",
  currency: CURRENCY.EUR,
  battery: bat(-3700, 50, { highest: { soc: 100, time: hoursFromNow(1.5), limit: true } }),
};

export const BatteryAndGrid = Template.bind({});
BatteryAndGrid.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 0,
  gridPower: 1200,
  homePower: 2000,
  tariffGrid: 0.25,
  tariffFeedIn: 0.08,
  currency: CURRENCY.EUR,
  battery: {
    power: 800,
    soc: 77,
    capacity: 34.3,
    devices: [
      { soc: 44.999, capacity: 13.3, power: 350, controllable: true },
      { soc: 82.3331, capacity: 21, power: 450, controllable: false },
    ],
  },
};

export const BatteryCharging = Template.bind({});
BatteryCharging.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 5000,
  gridPower: -1300,
  homePower: 800,
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 1400,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
  battery: { power: -1500, soc: 75, capacity: 10 },
};

export const GridPVAndBattery = Template.bind({});
GridPVAndBattery.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 1000,
  gridPower: 700,
  homePower: 3300,
  battery: { power: 1500, soc: 30, capacity: 10 },
};

export const BatteryThresholds = Template.bind({});
BatteryThresholds.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 8700,
  gridPower: -500,
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 5000,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "2",
      icon: "bus",
      charging: true,
      displayTitle: "Garage",
      chargePower: 2500,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
  battery: { power: -700, soc: 95, capacity: 10 },
};

export const PVThresholds = Template.bind({});
PVThresholds.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 300,
  gridPower: 6500,
  homePower: 1000,
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 5000,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "2",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 1600,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
  battery: { power: 800, soc: 76, capacity: 10 },
};

export const GridOnly = Template.bind({});
GridOnly.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 0,
  gridPower: 6500,
  homePower: 1000,
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 5500,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "2",
      icon: "car",
      charging: false,
      displayTitle: "Garage",
      chargePower: 0,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "3",
      icon: "car",
      charging: false,
      displayTitle: "Garage",
      chargePower: 0,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "4",
      icon: "car",
      charging: false,
      displayTitle: "Garage",
      chargePower: 0,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
  battery: { power: 0, soc: 0, capacity: 10 },
};

export const LowPower = Template.bind({});
LowPower.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 700,
  gridPower: -300,
  homePower: 300,
  battery: { power: -100, soc: 55, capacity: 10 },
  tariffGrid: 0.25,
  tariffFeedIn: 0.08,
  currency: CURRENCY.EUR,
};

export const CO2 = Template.bind({});
CO2.args = {
  gridConfigured: true,
  pvConfigured: true,
  pvPower: 7300,
  gridPower: -2300,
  homePower: 800,
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 1000,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "2",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 1000,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
    {
      id: "3",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 2200,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
  tariffGrid: 0.25,
  tariffFeedIn: 0.08,
  tariffCo2: 723,
  smartCostType: "co2",
  currency: CURRENCY.EUR,
  pv: [{ power: 5000 }, { power: 2300 }],
};

export const UnknownInput = Template.bind({});
UnknownInput.args = {
  gridConfigured: true,
  pvConfigured: true,
  pvPower: 2000,
  gridPower: -2000,
  loadpoints: [
    {
      id: "1",
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      chargePower: 1000,
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
};

export const UnknownInputFill = Template.bind({});
UnknownInputFill.args = {
  gridConfigured: true,
  pvConfigured: true,
  batteryConfigured: true,
  pvPower: 500,
  gridPower: 0,
  battery: { power: -1000, soc: 0, capacity: 10 },
  loadpoints: [],
};

export const UnknownOutput = Template.bind({});
UnknownOutput.args = {
  gridConfigured: true,
  pvConfigured: true,
  pvPower: 3000,
  gridPower: -1000,
  loadpoints: [
    {
      id: "1",
      chargePower: 1700,
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
};

export const UnknownOutputLessThan10Percent = Template.bind({});
UnknownOutputLessThan10Percent.args = {
  gridConfigured: true,
  pvConfigured: true,
  pvPower: 3000,
  gridPower: -1000,
  loadpoints: [
    {
      id: "1",
      chargePower: 1800,
      icon: "car",
      charging: true,
      displayTitle: "Garage",
      vehicleSoc: 50,
      chargerFeatureHeating: false,
    },
  ],
};
