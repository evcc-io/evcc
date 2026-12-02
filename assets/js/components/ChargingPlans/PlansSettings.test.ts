import { shallowMount } from "@vue/test-utils";
import { expect, test, vi } from "vite-plus/test";
import PlansSettings from "./PlansSettings.vue";
import { SMART_COST_TYPE } from "@/types/evcc";

test("CO2 strategy previews emissions rather than grid prices", async () => {
  const update = vi
    .spyOn(PlansSettings.methods!, "updatePlanDebounced")
    .mockImplementation(() => {});
  const start = new Date("2026-12-02T16:00:00Z").getTime();
  const end = new Date("2026-12-02T17:00:00Z").getTime();
  const wrapper = shallowMount(PlansSettings, {
    props: {
      smartCostType: SMART_COST_TYPE.PRICE_FORECAST,
      effectivePlanStrategy: { co2: true, continuous: false, precondition: 0 },
      forecast: {
        planner: [{ start, end, value: 0.3 }],
        co2: [{ start, end, value: 100 }],
      },
    },
    global: { mocks: { $t: (key: string) => key, $i18n: { locale: "en" } } },
  });

  expect(wrapper.vm.chargingPlanPreviewProps.smartCostType).toBe(SMART_COST_TYPE.CO2);
  expect(wrapper.vm.chargingPlanPreviewProps.rates[0].value).toBe(100);

  await wrapper.setProps({
    effectivePlanStrategy: { continuous: false, precondition: 0 },
  });
  expect(wrapper.vm.chargingPlanPreviewProps.smartCostType).toBe(SMART_COST_TYPE.PRICE_FORECAST);
  expect(wrapper.vm.chargingPlanPreviewProps.rates[0].value).toBe(0.3);

  wrapper.unmount();
  update.mockRestore();
});
