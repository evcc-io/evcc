import { flushPromises, mount, config } from "@vue/test-utils";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import AuthorizeModal from "./AuthorizeModal.vue";
import en from "../../../../i18n/en.json";

const post = vi.fn();
vi.mock("@/api", () => ({
  default: { post: (...args: unknown[]) => post(...args) },
  allowClientError: {},
}));

const lookup = (key: string): string | undefined => {
  const v = key.split(".").reduce<any>((o, k) => o?.[k], en);
  return typeof v === "string" ? v : undefined;
};
config.global.mocks["$t"] = (key: string) => lookup(key) ?? key;

const GenericModal = {
  template: "<div><slot /></div>",
  methods: { open: vi.fn(), close: vi.fn() },
};

const submit = async (pin: string) => {
  const wrapper = mount(AuthorizeModal, { global: { stubs: { GenericModal } } });
  (wrapper.vm as any).open("1");
  await wrapper.find("input").setValue(pin);
  await wrapper.find("form").trigger("submit");
  await flushPromises();
  return wrapper;
};

describe("AuthorizeModal", () => {
  beforeEach(() => {
    post.mockReset();
  });

  test("sends pin", async () => {
    post.mockResolvedValue({ status: 200 });
    const wrapper = await submit("1234");
    expect(post).toHaveBeenCalledWith("loadpoints/1/authorize", { pin: "1234" }, {});
    expect(wrapper.find("[role=alert]").exists()).toBe(false);
  });

  test("shows wrong pin", async () => {
    post.mockResolvedValue({ status: 403, data: {} });
    const wrapper = await submit("0000");
    expect(wrapper.find("[role=alert]").text()).toBe(en.main.authorizeModal.invalidPin);
  });

  test("shows failed request", async () => {
    post.mockRejectedValue(new Error("network"));
    const wrapper = await submit("1234");
    expect(wrapper.find("[role=alert]").text()).toBe(en.main.authorizeModal.failed);
  });
});
