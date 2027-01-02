import { mount } from "@vue/test-utils";
import { expect, expectTypeOf, test } from "vite-plus/test";
import { defineComponent } from "vue";
import collector from "./collector";

const Target = defineComponent({
  props: {
    power: { type: Number, required: true },
    label: String,
  },
});

test("collects declared props from the component instance", () => {
  const Source = defineComponent({
    mixins: [collector],
    data: () => ({ power: 42 as const }),
    computed: {
      label(): string {
        return "Charger";
      },
      unrelated(): never {
        throw new Error("Unrelated fields should not be read");
      },
      forwarded() {
        return this.collectProps(Target);
      },
    },
    render: () => null,
  });
  const wrapper = mount(Source);

  expect(wrapper.vm.forwarded).toEqual({ power: 42, label: "Charger" });
  expectTypeOf(wrapper.vm.forwarded.power).toEqualTypeOf<42>();
  expectTypeOf(wrapper.vm.forwarded.label).toEqualTypeOf<string>();
  wrapper.unmount();
});

test("uses fallback values for absent props and prefers the component instance", () => {
  const Source = defineComponent({
    mixins: [collector],
    data: () => ({ power: 42 as const }),
    render: () => null,
  });
  const wrapper = mount(Source);
  const props = wrapper.vm.collectProps(Target, { power: 10, label: "Charger" } as const);

  expect(props).toEqual({ power: 42, label: "Charger" });
  expectTypeOf(props.power).toEqualTypeOf<42>();
  expectTypeOf(props.label).toEqualTypeOf<"Charger">();
  wrapper.unmount();
});

test("checks both sources and leaves missing props absent", () => {
  defineComponent({
    mixins: [collector],
    data: () => ({ power: "42" }),
    computed: {
      forwarded(): object {
        // @ts-expect-error The target expects a number.
        return this.collectProps(Target);
      },
    },
  });
  const wrapper = mount(defineComponent({ mixins: [collector], render: () => null }));
  // @ts-expect-error The fallback must also supply a number.
  wrapper.vm.collectProps(Target, { power: "42" });
  const props = wrapper.vm.collectProps(Target, { label: "Charger" });

  expect(props).toEqual({ label: "Charger" });
  expectTypeOf(props).not.toExtend<InstanceType<typeof Target>["$props"]>();
  wrapper.unmount();
});
