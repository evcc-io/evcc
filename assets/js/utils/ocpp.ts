import {
  OCPP_FORWARDER_MODE,
  OCPP_STATION_STATUS,
  type Ocpp,
  type OcppForwarder,
  type OcppForwarderRule,
  type OcppForwarderSession,
} from "@/types/evcc";

export function getOcppUrl(ocpp: Ocpp): string {
  // User specified url, e.g., for reverse proxy setups
  if (ocpp.status?.externalUrl) {
    return ocpp.status.externalUrl;
  }
  return `ws://${window.location.hostname}:${ocpp.config.port}/`;
}

export function getOcppUrlWithStationId(ocpp: Ocpp): string {
  return `${getOcppUrl(ocpp)}<stationId>`;
}

export type OcppForwardingState = "connected" | "connecting" | "waiting";

export interface OcppForwardingEntry {
  /** Position among the forwardings of its station. */
  index: number;
  host: string;
  mode: OCPP_FORWARDER_MODE;
  state: OcppForwardingState;
  error?: string;
}

export interface OcppStationEntry {
  id: string;
  status: OCPP_STATION_STATUS;
  title?: string;
  forwardings: OcppForwardingEntry[];
}

// host of the upstream URL, scheme and path stripped
const upstreamHost = (url: string): string => {
  try {
    return new URL(url).host || url;
  } catch {
    return url;
  }
};

// a station has one session above reporting, reporting sessions are told apart by their upstream
export function forwardingSession(
  rule: OcppForwarderRule,
  sessions: OcppForwarderSession[]
): OcppForwarderSession | undefined {
  const own = sessions.filter((s) => s.chargerId === rule.stationId);
  if (rule.mode !== OCPP_FORWARDER_MODE.REPORT) {
    return own.find((s) => s.mode !== OCPP_FORWARDER_MODE.REPORT);
  }
  const url = (rule.upstreamUrl || "").replace(/\/+$/, "");
  return own.find(
    (s) =>
      s.mode === OCPP_FORWARDER_MODE.REPORT &&
      s.upstreamUrl === url &&
      (s.upstreamStationId || "") === (rule.upstreamStationId || "")
  );
}

// published stations first, then stations that only have forwardings, each sorted by id
export function stationEntries(
  ocpp: Ocpp,
  forwarder: OcppForwarder,
  stationTitles: Record<string, string> = {}
): OcppStationEntry[] {
  const sessions = forwarder.status || [];
  const byId = new Map<string, OcppStationEntry>();
  const entry = (id: string, status: OCPP_STATION_STATUS): OcppStationEntry => {
    const result = byId.get(id) || { id, status, title: stationTitles[id], forwardings: [] };
    byId.set(id, result);
    return result;
  };

  const published = (ocpp.status?.stations ?? []).map((s) => entry(s.id, s.status));

  for (const rule of forwarder.config || []) {
    if (rule.stationId === "*") continue;
    const station = entry(rule.stationId, OCPP_STATION_STATUS.UNKNOWN);
    const session = forwardingSession(rule, sessions);
    let state: OcppForwardingState = "waiting";
    if (session?.upstreamConnected) state = "connected";
    else if (station.status === OCPP_STATION_STATUS.CONNECTED) state = "connecting";
    station.forwardings.push({
      index: station.forwardings.length,
      host: upstreamHost(rule.upstreamUrl),
      mode: rule.mode,
      state,
      error: session?.error,
    });
  }

  const rank = (e: OcppStationEntry) => (published.includes(e) ? 0 : 1);
  return [...byId.values()].sort((a, b) => rank(a) - rank(b) || a.id.localeCompare(b.id));
}
