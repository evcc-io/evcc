import { shallowMount } from "@vue/test-utils";
import { describe, expect, test } from "vite-plus/test";
import PropertyEntry from "./PropertyEntry.vue";

const hint = (props: Record<string, unknown>) =>
  (
    shallowMount(PropertyEntry, {
      props: { Name: "maxchargerate", Type: "Int", Unit: "%", ...props },
      global: {
        mocks: {
          $t: (key: string, p: Record<string, string>) => `${key}:${p["power"]}/${p["max"]}`,
        },
      },
    }).vm as unknown as { chargeRateHint?: string }
  ).chargeRateHint;

describe("PropertyEntry charge rate hint", () => {
  test("shows the power of the rate", () => {
    expect(hint({ modelValue: 25, formValues: { maxchargepower: 12800 } })).toBe(
      "config.meter.chargeRateHint:3.2 kW/12.8 kW"
    );
  });

  test("uses the default rate", () => {
    expect(hint({ Default: 100, formValues: { maxchargepower: 6000 } })).toBe(
      "config.meter.chargeRateHint:6.0 kW/6.0 kW"
    );
  });

  test("hidden without max charge power", () => {
    expect(hint({ modelValue: 25, formValues: {} })).toBeUndefined();
  });

  test("only for maxchargerate", () => {
    expect(
      hint({ Name: "maxchargepower", modelValue: 25, formValues: { maxchargepower: 1 } })
    ).toBeUndefined();
  });
});
