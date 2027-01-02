import OcppModal from "./OcppModal.vue";
import {
  OCPP_FORWARDER_MODE as MODE,
  OCPP_STATION_STATUS,
  type Ocpp,
  type OcppForwarderRule,
  type OcppForwarderSession,
  type OcppStationStatus,
} from "@/types/evcc";
import type { Meta, StoryFn } from "@storybook/vue3";

export default {
  title: "Config/OcppModal",
  component: OcppModal,
} as Meta<typeof OcppModal>;

const ocpp = (stations: OcppStationStatus[]): Ocpp => ({
  config: { port: 8887 },
  status: { stations },
});

const stations: OcppStationStatus[] = [
  { id: "EVB-P21345678", status: OCPP_STATION_STATUS.CONNECTED },
  { id: "ABL-7711", status: OCPP_STATION_STATUS.CONNECTED },
  { id: "KEBA-22334455", status: OCPP_STATION_STATUS.CONFIGURED },
  { id: "ZAPTEC-ZAP000123", status: OCPP_STATION_STATUS.CONNECTED },
];

const stationTitles = {
  "EVB-P21345678": "Garage",
  "ABL-7711": "Carport",
  "KEBA-22334455": "Guest parking",
};

const rules: OcppForwarderRule[] = [
  { stationId: "ABL-7711", upstreamUrl: "wss://billing.example.com/ocpp", mode: MODE.AUTHORIZE },
  { stationId: "ABL-7711", upstreamUrl: "wss://reporting.example.com/ocpp", mode: MODE.REPORT },
  {
    stationId: "KEBA-22334455",
    upstreamUrl: "wss://ocpp.backoffice.example.org/1.6/",
    mode: MODE.CONTROL,
  },
  {
    stationId: "ZAPTEC-ZAP000123",
    upstreamUrl: "wss://reporting.example.com/ocpp",
    mode: MODE.REPORT,
  },
  {
    stationId: "OLD-STATION-01",
    upstreamUrl: "wss://reporting.example.com/ocpp",
    mode: MODE.REPORT,
  },
];

const session = (
  chargerId: string,
  upstreamUrl: string,
  mode: MODE,
  rest: Partial<OcppForwarderSession> = {}
): OcppForwarderSession => ({ chargerId, upstreamUrl, mode, upstreamConnected: false, ...rest });

const sessions: OcppForwarderSession[] = [
  session("ABL-7711", "wss://billing.example.com/ocpp", MODE.AUTHORIZE, {
    upstreamConnected: true,
  }),
  session("ABL-7711", "wss://reporting.example.com/ocpp", MODE.REPORT, { upstreamConnected: true }),
  session("KEBA-22334455", "wss://ocpp.backoffice.example.org/1.6", MODE.CONTROL),
  session("ZAPTEC-ZAP000123", "wss://reporting.example.com/ocpp", MODE.REPORT, {
    error: "dial upstream: 401 Unauthorized",
  }),
  session("OLD-STATION-01", "wss://reporting.example.com/ocpp", MODE.REPORT),
];

const Template: StoryFn<typeof OcppModal> = (args) => ({
  components: { OcppModal },
  setup() {
    return { args };
  },
  template: '<OcppModal v-bind="args" />',
  mounted() {
    const el = document.getElementById("ocppModal");
    if (el) {
      import("bootstrap/js/dist/modal").then(({ default: Modal }) => {
        Modal.getOrCreateInstance(el).show();
      });
    }
  },
});

export const NoStations = Template.bind({});
NoStations.args = { ocpp: ocpp([]) };

export const WithoutForwarding = Template.bind({});
WithoutForwarding.args = { ocpp: ocpp(stations), stationTitles };

export const WithForwarding = Template.bind({});
WithForwarding.args = {
  ocpp: ocpp(stations),
  stationTitles,
  forwarder: { config: rules, status: sessions },
};
