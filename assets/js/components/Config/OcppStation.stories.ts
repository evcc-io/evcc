import OcppStation from "./OcppStation.vue";
import { OCPP_FORWARDER_MODE as MODE, OCPP_STATION_STATUS as STATUS } from "@/types/evcc";
import type { OcppForwardingEntry } from "@/utils/ocpp";
import type { Meta, StoryFn } from "@storybook/vue3";

export default {
  title: "Config/OcppStation",
  component: OcppStation,
  argTypes: {
    status: { control: "select", options: Object.values(STATUS) },
  },
} as Meta<typeof OcppStation>;

const Template: StoryFn<typeof OcppStation> = (args) => ({
  components: { OcppStation },
  setup() {
    return { args };
  },
  // width of the station list inside the OCPP modal
  template: '<div style="max-width: 434px"><OcppStation v-bind="args" /></div>',
});

const forwardings = (...list: Omit<OcppForwardingEntry, "index">[]): OcppForwardingEntry[] =>
  list.map((forwarding, index) => ({ ...forwarding, index }));

const billing = { host: "billing.example.com", mode: MODE.AUTHORIZE, state: "connected" } as const;
const reporting = { host: "reporting.example.com", mode: MODE.REPORT, state: "connected" } as const;

const station = { stationId: "ABL-7711", title: "Carport", status: STATUS.CONNECTED };

export const NoForwarding = Template.bind({});
NoForwarding.args = { ...station };

export const Several = Template.bind({});
Several.args = {
  ...station,
  forwardings: forwardings(billing, reporting, {
    host: "ere.registry.example.nl",
    mode: MODE.REPORT,
    state: "connecting",
    error: "connection refused",
  }),
};

export const StationNotConnected = Template.bind({});
StationNotConnected.args = {
  stationId: "KEBA-22334455",
  title: "Guest parking",
  status: STATUS.CONFIGURED,
  forwardings: forwardings({ ...reporting, state: "waiting" }),
};

export const StationUnknown = Template.bind({});
StationUnknown.args = {
  stationId: "OLD-STATION-01",
  status: STATUS.UNKNOWN,
  forwardings: forwardings({ ...reporting, state: "waiting" }),
};

export const NoTitle = Template.bind({});
NoTitle.args = {
  stationId: "ZAPTEC-ZAP000123",
  status: STATUS.CONNECTED,
  forwardings: forwardings(reporting),
};

export const LongTexts = Template.bind({});
LongTexts.args = {
  stationId: "ALFEN-ACE0123456789-EU-NORTH-VISITOR-12-BAY-EXTENSION",
  title: "Underground car park, visitor bay 12 north entrance",
  status: STATUS.CONNECTED,
  forwardings: forwardings(
    { ...billing, host: "ocpp-eu-west-1.charging.backoffice.example.org" },
    {
      ...reporting,
      state: "connecting",
      error:
        "dial upstream: tls: failed to verify certificate: x509: certificate signed by unknown authority",
    }
  ),
};
