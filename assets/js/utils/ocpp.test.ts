import { describe, expect, test } from "vite-plus/test";
import { stationEntries } from "./ocpp";
import { OCPP_FORWARDER_MODE as MODE, OCPP_STATION_STATUS as STATUS } from "@/types/evcc";

describe("stationEntries", () => {
  const ocpp = {
    config: { port: 8887 },
    status: {
      stations: [
        { id: "B", status: STATUS.CONNECTED },
        { id: "A", status: STATUS.CONFIGURED },
      ],
    },
  };

  test("stations without forwardings, sorted", () => {
    const result = stationEntries(ocpp, { config: [], status: [] }, { A: "Garage" });
    expect(result).toEqual([
      { id: "A", status: STATUS.CONFIGURED, title: "Garage", forwardings: [] },
      { id: "B", status: STATUS.CONNECTED, title: undefined, forwardings: [] },
    ]);
  });

  test("forwardings with state per session", () => {
    const rule = (stationId: string, host: string, mode: MODE) => ({
      stationId,
      upstreamUrl: `wss://${host}/ocpp/`,
      mode,
    });
    const session = (chargerId: string, host: string, mode: MODE, rest = {}) => ({
      chargerId,
      upstreamUrl: `wss://${host}/ocpp`,
      mode,
      upstreamConnected: false,
      ...rest,
    });
    const result = stationEntries(ocpp, {
      config: [
        rule("B", "billing.example.com", MODE.AUTHORIZE),
        rule("B", "one.example.com", MODE.REPORT),
        rule("B", "two.example.com", MODE.REPORT),
        rule("B", "three.example.com", MODE.REPORT),
        rule("A", "billing.example.com", MODE.CONTROL),
        rule("gone", "billing.example.com", MODE.REPORT),
        rule("*", "all.example.com", MODE.REPORT),
      ],
      status: [
        session("B", "billing.example.com", MODE.AUTHORIZE, { upstreamConnected: true }),
        session("B", "two.example.com", MODE.REPORT, { error: "refused" }),
        session("B", "three.example.com", MODE.REPORT),
        session("A", "billing.example.com", MODE.CONTROL),
      ],
    });

    expect(result.map((e) => e.id)).toEqual(["A", "B", "gone"]);
    expect(result[2]?.status).toBe(STATUS.UNKNOWN);
    expect(result[1]?.forwardings).toEqual([
      {
        index: 0,
        host: "billing.example.com",
        mode: MODE.AUTHORIZE,
        state: "connected",
        error: undefined,
      },
      {
        index: 1,
        host: "one.example.com",
        mode: MODE.REPORT,
        state: "connecting",
        error: undefined,
      },
      {
        index: 2,
        host: "two.example.com",
        mode: MODE.REPORT,
        state: "connecting",
        error: "refused",
      },
      {
        index: 3,
        host: "three.example.com",
        mode: MODE.REPORT,
        state: "connecting",
        error: undefined,
      },
    ]);
    expect(result[0]?.forwardings.map((f) => f.state)).toEqual(["waiting"]);
    expect(result[2]?.forwardings.map((f) => f.state)).toEqual(["waiting"]);
  });
});
