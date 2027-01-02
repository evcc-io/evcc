import { computed, reactive } from "vue";
import type { NotificationInput, State } from "./types/evcc";
import { convertToUiLoadpoints } from "./uiLoadpoints";
import { useDebouncedComputed } from "./utils/useDebouncedComputed";
import { expandForecast, withSolarDetails } from "./utils/forecast";
import settings from "./settings";

function setProperty(obj: Record<string, unknown>, [prop, ...rest]: string[], value: unknown) {
  if (prop === undefined) return;
  const current = obj[prop];
  if (rest.length) {
    if (current && typeof current === "object") {
      setProperty(current as Record<string, unknown>, rest, value);
    } else {
      obj[prop] = {};
      setProperty(obj[prop] as Record<string, unknown>, rest, value);
    }
  } else if (value && typeof value === "object" && !Array.isArray(value)) {
    obj[prop] = { ...(current as object), ...value };
  } else {
    obj[prop] = value;
  }
}

const initialState: State = {
  offline: false,
  loadpoints: [],
  vehicles: {},
  forecast: {},
};

const state = reactive(initialState);

// create derived loadpoints array with ui specific fields (defaults, browser settings, ...); debounce for better performance
const uiLoadpoints = useDebouncedComputed(
  () => convertToUiLoadpoints(state.loadpoints, state.vehicles),
  () => [state.loadpoints, state.vehicles, settings.loadpoints],
  50
);

// derived forecast with slots expanded to objects with unix milliseconds; lazy,
// only computed while a forecast consumer is mounted
const uiForecastSeries = computed(() => expandForecast(state.forecast));
const uiForecast = computed(() =>
  withSolarDetails(uiForecastSeries.value, state.forecast?.solarDetails)
);

export interface Store {
  state: State; // raw state from websocket
  uiLoadpoints: typeof uiLoadpoints;
  uiForecast: typeof uiForecast;
  offline(value: boolean): void;
  update(msg: Record<string, unknown> & { log?: NotificationInput }): void;
  reset(): void;
}

const store: Store = {
  state,
  uiLoadpoints,
  uiForecast,
  offline(value: boolean) {
    state.offline = value;
  },
  update(msg) {
    Object.keys(msg).forEach(function (k) {
      if (k === "log") {
        if (msg.log) window.app.raise(msg.log);
      } else {
        setProperty(state as unknown as Record<string, unknown>, k.split("."), msg[k]);
      }
    });
  },
  reset() {
    console.log("resetting state");
    // reset to initial state
    const values = state as unknown as Record<string, unknown>;
    Object.entries(initialState).forEach(function ([k, value]) {
      // connection state, only changed by explicit server messages
      if (k === "offline" || k === "apiReady") return;

      values[k] = Array.isArray(value) ? [] : undefined;
    });
  },
};

export default store;
