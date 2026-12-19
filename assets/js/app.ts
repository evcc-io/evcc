import "bootstrap/dist/css/bootstrap.min.css";
import "../css/app.css";
import Dropdown from "bootstrap/js/dist/dropdown";
import { createApp, defineComponent, h } from "vue";
import { VueHeadMixin, createHead } from "@unhead/vue/client";
import App from "./views/App.vue";
import setupRouter from "./router.ts";
import setupI18n from "./i18n.ts";
import tooltip from "./directives/tooltip.ts";
import { watchThemeChanges } from "./theme.ts";
import { applyUrlSettings } from "./urlSettings.ts";
import { appDetection, sendToApp } from "./utils/native";
import { cleanAuthStash } from "./utils/authStash";
import store from "./store";
import type { Notification } from "./types/evcc";

// keep dropdown menus out of the fixed bottom tab bar and safe-area inset
Dropdown.Default.popperConfig = (defaultConfig) => {
  const bottom = document.querySelector<HTMLElement>(".bottom-tab-bar")?.offsetHeight ?? 0;
  return {
    ...defaultConfig,
    modifiers: [
      ...(defaultConfig.modifiers ?? []),
      { name: "flip", options: { padding: { bottom } } },
      { name: "preventOverflow", options: { padding: { bottom } } },
    ],
  };
};

cleanAuthStash();

// Chrome Android with inline time segments only opens the picker via its icon
document.addEventListener("click", (e) => {
  const input = e.target;
  if (!(input instanceof HTMLInputElement) || input.type !== "time") return;
  if ((e as PointerEvent).pointerType !== "touch") return;
  try {
    input.showPicker();
  } catch {
    // disabled, readonly or cross-origin iframe (e.g. Home Assistant panel)
  }
});

// after an update the old hashed chunks are gone, a reload picks up the new index
// https://vite.dev/guide/build#load-error-handling
window.addEventListener("vite:preloadError", () => {
  const last = Number(sessionStorage.getItem("chunkReload"));
  if (Date.now() - last < 10_000) return;
  sessionStorage.setItem("chunkReload", String(Date.now()));
  window.location.reload();
});

// lazy load smoothscroll polyfill. mainly for safari < 15.4
if (!window.CSS.supports("scroll-behavior", "smooth")) {
  console.log("no native smoothscroll support. polyfilling...");
  import("smoothscroll-polyfill").then((module) => {
    module.polyfill();
  });
}

// messages that differ only in numbers count as the same notification
const dedupeKey = (message: string | string[]) =>
  JSON.stringify(message).replace(/\d+([.,]\d+)*/g, "#");

const app = createApp(
  defineComponent({
    data() {
      return { notifications: [] as Notification[], wsOffline: false };
    },
    computed: {
      offline(): boolean {
        // no data yet on first connect is not offline, avoids a flashing banner
        return this.wsOffline || store.state.apiReady === false;
      },
    },
    watch: {
      offline(value) {
        console.log(`we are ${value ? "offline" : "online"}`);
      },
    },
    methods: {
      raise(msg: Notification) {
        if (this.offline) return;
        if (!msg.level) msg.level = "error";
        const now = new Date();
        const key = dedupeKey(msg.message);
        const existingMsg = this.notifications.find(
          (n: Notification) =>
            dedupeKey(n.message) === key && n.lp === msg.lp && n.area === msg.area
        );
        if (existingMsg) {
          existingMsg.count++;
          existingMsg.time = now;
          existingMsg.message = msg.message;
          existingMsg.level = msg.level;
          // move to front
          this.notifications = [
            existingMsg,
            ...this.notifications.filter((n: Notification) => n !== existingMsg),
          ];
        } else {
          this.notifications = [
            { ...msg, count: 1, time: now },
            ...this.notifications.slice(0, 14), // keep only last 15
          ];
        }
      },
      clear() {
        this.notifications = [];
      },
      setOnline() {
        this.wsOffline = false;
        sendToApp({ type: "online" });
      },
      setOffline() {
        this.wsOffline = true;
        sendToApp({ type: "offline" });
      },
    },
    render() {
      return h(App, { notifications: this.notifications, offline: this.offline });
    },
  })
);

applyUrlSettings();

const i18n = setupI18n();
const head = createHead();
const router = setupRouter(i18n.global);

app.use(i18n);
app.use(router);
app.use(head);
app.mixin(VueHeadMixin);
app.directive("tooltip", tooltip);
window.app = app.mount("#app");

watchThemeChanges();
appDetection(router);

if (window.evcc?.customCss) {
  const link = document.createElement("link");
  link.href = `./custom.css`;
  link.rel = "stylesheet";
  document.head.appendChild(link);
}
