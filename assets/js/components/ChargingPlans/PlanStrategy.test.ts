import { mount } from "@vue/test-utils";
import { describe, expect, test } from "vite-plus/test";
import PlanStrategy from "./PlanStrategy.vue";
import { SMART_COST_TYPE } from "@/types/evcc";

const global = {
  mocks: {
    $t: (key: string) => key,
    $i18n: { locale: "en" },
  },
};

describe("CO2 optimization", () => {
  test("selects cleanest alongside grid price strategies", async () => {
    const wrapper = mount(PlanStrategy, {
      props: { smartCostType: SMART_COST_TYPE.PRICE_FORECAST, co2Available: true },
      global,
    });
    const select = wrapper.get("select");
    expect(select.findAll("option").map((option) => option.text())).toEqual([
      "main.chargingPlan.optimization.cheapest",
      "main.chargingPlan.optimization.continuous",
      "main.chargingPlan.optimization.cleanest",
    ]);

    await select.setValue("co2");
    expect(wrapper.emitted("update")?.at(-1)).toEqual([
      { co2: true, continuous: false, precondition: 0 },
    ]);
    expect(wrapper.vm.summary).toBe("main.chargingPlan.optimization.cleanest");
    expect(wrapper.vm.optimizationDescription).toBe(
      "main.chargingPlan.optimization.cleanestDescription"
    );

    await select.setValue("true");
    expect(wrapper.emitted("update")?.at(-1)).toEqual([
      { co2: false, continuous: true, precondition: 0 },
    ]);
    await select.setValue("false");
    expect(wrapper.emitted("update")?.at(-1)).toEqual([
      { co2: false, continuous: false, precondition: 0 },
    ]);
    wrapper.unmount();
  });

  test("keeps cleanest available with a static grid tariff", async () => {
    const wrapper = mount(PlanStrategy, {
      props: { smartCostType: SMART_COST_TYPE.PRICE_STATIC, co2Available: true },
      global,
    });
    const select = wrapper.get("select");
    expect(select.attributes("disabled")).toBeUndefined();
    expect(select.get('option[value="false"]').attributes("disabled")).toBeDefined();
    await select.setValue("co2");
    expect(wrapper.vm.preconditionDisabled).toBe(false);
    expect(wrapper.vm.optimizationDescription).toBe(
      "main.chargingPlan.optimization.cleanestDescription"
    );
    await wrapper.setProps({ co2: true, precondition: 900 });
    expect(wrapper.vm.localCo2).toBe(true);
    expect(wrapper.vm.localPrecondition).toBe(900);
    wrapper.unmount();
  });

  test("preserves tariff-only options", () => {
    for (const smartCostType of [SMART_COST_TYPE.PRICE_FORECAST, SMART_COST_TYPE.CO2]) {
      const wrapper = mount(PlanStrategy, { props: { smartCostType }, global });
      expect(wrapper.get("select").findAll("option")).toHaveLength(2);
      expect(wrapper.vm.cheapestKey).toBe(
        smartCostType === SMART_COST_TYPE.CO2 ? "cleanest" : "cheapest"
      );
      wrapper.unmount();
    }
  });
});
