import { shallowMount } from "@vue/test-utils";
import { describe, expect, test } from "vite-plus/test";
import Energyflow from "./Energyflow.vue";
import { OPTIMIZER_AUTOMATIC } from "@/types/evcc";

const limitSet = (props: Record<string, unknown>) =>
  (
    shallowMount(Energyflow, {
      props: { batteryConfigured: true, batteryGridChargeLimit: 0.22, ...props },
      global: { mocks: { $t: (key: string) => key } },
    }).vm as unknown as { batteryGridChargeLimitSet: boolean }
  ).batteryGridChargeLimitSet;

describe("Energyflow grid charge limit", () => {
  test("shown when set", () => {
    expect(limitSet({})).toBe(true);
    expect(limitSet({ optimizerAutomatic: OPTIMIZER_AUTOMATIC.OFF })).toBe(true);
  });

  test("hidden in optimizer automatic mode", () => {
    expect(limitSet({ optimizerAutomatic: OPTIMIZER_AUTOMATIC.BATTERY })).toBe(false);
    expect(limitSet({ optimizerAutomatic: OPTIMIZER_AUTOMATIC.FULL })).toBe(false);
  });

  test("hidden when not set", () => {
    expect(limitSet({ batteryGridChargeLimit: undefined })).toBe(false);
  });
});
