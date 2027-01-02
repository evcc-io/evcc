// Source of truth for the state API schema (scripts/state-schema). When adding
// or changing state types: add a JSDoc description and run `npm run openapi` to
// regenerate server/openapi.state.yaml and server/mcp/openapi.json.

// react-native-webview
interface WebView {
  postMessage: (message: string) => void;
}

declare global {
  interface Window {
    app: any;
    evcc?: {
      version: string;
      commit: string;
      customCss: boolean;
      customLogo: boolean;
      customBrand: string;
      customWebsite: string;
      customEmail: string;
      customPhone: string;
      customTheme: THEME;
      customExtTitle: string;
    };
  }
  interface Window {
    ReactNativeWebView?: WebView;
    evccAppCapabilities?: string[];
  }
}

/** Status of configured vehicle authentication providers, keyed by provider name. */
export type AuthProviders = Record<string, { id: string; authenticated: boolean }>;

export type DeviceColors = Record<string, string>;

/** Setup checklist item. */
export type OnboardingItem =
  | "battery"
  | "pv"
  | "grid"
  | "loadpoint"
  | "heater"
  | "consumer"
  | "gridImport"
  | "gridExport"
  | "co2"
  | "solar";
/** Setup wizard and checklist state. */
export interface OnboardingState {
  /** Setup wizard was finished or skipped. */
  done: boolean;
  /** Dismissed setup checklist items. */
  dismissed: OnboardingItem[];
}
/** Color assigned to a device for consistent UI display. */
export type DeviceColorEntry = {
  /** Device title the color is assigned to. */
  title: string;
  /** Assigned color as CSS value. */
  color: string;
};

/** MQTT integration configuration. */
export interface MqttConfig {
  /** Broker address. */
  broker: string;
  /** Root topic all values are published under. */
  topic: string;
  /** Broker username. */
  user?: string;
  /** Broker password. Redacted. */
  password?: string;
  /** MQTT client id. */
  clientID?: string;
  /** Skip TLS certificate verification. */
  insecure?: boolean;
  /** CA certificate for TLS connections. */
  caCert?: string;
  /** Client certificate for TLS connections. */
  clientCert?: string;
  /** Client key for TLS connections. */
  clientKey?: string;
}

/** InfluxDB integration configuration. */
export interface InfluxConfig {
  /** InfluxDB server URL. */
  url: string;
  /** Database name (InfluxDB 1.x) or bucket (InfluxDB 2.x). */
  database: string;
  /** Organization (InfluxDB 2.x). */
  org: string;
  /** Access token (InfluxDB 2.x). Redacted. */
  token?: string;
  /** Username (InfluxDB 1.x). */
  user?: string;
  /** Password (InfluxDB 1.x). Redacted. */
  password?: string;
  /** Skip TLS certificate verification. */
  insecure?: boolean;
}

/** Network configuration. */
export interface Network {
  /** URL schema, http or https. */
  schema?: string;
  /** Hostname. */
  host: string;
  /** HTTP port. */
  port: number;
  /** Externally reachable URL. */
  externalUrl?: string;
  /** URL in the local network. */
  internalUrl?: string;
}

/** Home energy management system configuration. */
export interface HemsConfig {
  /** A home energy management system is configured. */
  configured: boolean;
}

/** Current external limits imposed by the home energy management system. */
export interface HemsStatus {
  /** Consumption is currently limited. */
  dimmed?: boolean;
  /** Allowed grid export in %. Values below 100 mean production is curtailed. */
  curtailed?: number;
  /** Maximum allowed consumption power in W. */
  maxConsumptionPower?: number;
  /** Maximum allowed production power in W. */
  maxProductionPower?: number;
}

/** SMA Home Manager configuration. */
export interface ShmConfig {
  /** SMA vendor id. */
  vendorId: string;
  /** SMA device id. */
  deviceId: string;
  /** SMA device serial. */
  deviceSerial?: string;
}

/** A fatal startup error. */
export interface FatalError {
  /** Error message. */
  error: string;
  /** Device class the error originates from, like meter or charger. */
  class?: string;
  /** Name of the device that caused the error. */
  device?: string;
}

export type StatisticsPeriod = "30d" | "365d" | "thisYear" | "total";
export type StatisticsIndicator = "none" | "solar" | "price" | "savings" | "co2" | "co2saved";

/** Aggregated charging statistics for a time period. */
export interface StatisticsData {
  /** Average CO₂ emissions in g/kWh. */
  avgCo2: number;
  /** Average energy price per kWh in the configured currency. */
  avgPrice: number;
  /** Total charged energy in kWh. */
  chargedKWh: number;
  /** Share of solar energy in %. */
  solarPercentage: number;
}

/** Charging statistics, keyed by time period. */
export type Statistics = Record<StatisticsPeriod, StatisticsData>;

/**
 * Complete system state as returned by /api/state and pushed via websocket and MQTT.
 * This structure mirrors the internal UI state and carries no compatibility promise.
 * Fields may change or disappear between releases.
 */
export interface State {
  /** @internal */
  offline: boolean;
  /** Telemetry is enabled. */
  telemetry?: boolean;
  /** Experimental UI features are enabled. */
  experimental?: boolean;
  /** OCPP Report master switch is enabled. */
  ocppReportEnabled?: boolean;
  /** Initial setup is required. */
  setupRequired?: boolean;
  /** Setup wizard and checklist state. */
  onboarding?: OnboardingState;
  /** Startup has completed. */
  startupCompleted?: boolean;
  /** HTTP API is ready to accept requests. */
  apiReady?: boolean;
  /** Charging locations. One entry per configured loadpoint. */
  loadpoints: Loadpoint[];
  /** Price, CO₂ and solar production forecasts. */
  forecast: Forecast;
  /** Configured currency for all monetary values. */
  currency?: CURRENCY;
  /**
   * Configured site country as ISO 3166-1 alpha-2 code. Empty when not set.
   * @example "DE"
   */
  country?: string;
  /** Fatal startup errors. */
  fatal?: FatalError[];
  /** Status of configured vehicle authentication providers, keyed by provider name. */
  authProviders?: AuthProviders;
  /** @internal */
  evopt?: EvOpt;
  /** @internal */
  "evopt-explanation"?: EvOptExplanation;
  /** Running evcc version. */
  version?: string;
  /** Latest available evcc version. */
  availableVersion?: string;
  /**
   * Operating system and architecture.
   * @example "linux/amd64"
   */
  system?: string;
  /**
   * Time zone as IANA name. Empty if the system time zone has no known name.
   * @example "Europe/Berlin"
   */
  timezone?: string;
  /**
   * Time zone set in the site settings as IANA name, applies after a restart. Empty if the system time zone is used.
   * @example "Europe/Berlin"
   */
  timezoneConfigured?: string;
  /** Aggregated home battery state. */
  battery?: Battery;
  /** Current operation mode of the home battery. */
  batteryMode?: BATTERY_MODE;
  /** Grid meter data. */
  grid?: Meter;
  /** A grid meter is configured. */
  gridConfigured?: boolean;
  /** Grid connection, with or without neutral conductor. */
  gridConnection?: GRID_CONNECTION;
  /** Nominal grid voltage in V, line-to-line without neutral. */
  voltage?: number;
  /** Solar meters. One entry per configured meter. */
  pv?: Meter[];
  /** Total solar power in W. Sum of all solar meters. */
  pvPower?: number;
  /** Total solar production in kWh. */
  pvEnergy?: number;
  /** Auxiliary consumption meters. Their power is treated as available for charging. */
  aux?: Meter[];
  /** Total power of all auxiliary meters in W. */
  auxPower?: number;
  /** Additional meters for monitoring purposes. */
  ext?: Meter[];
  /** Consumption meters of individual devices for monitoring purposes. */
  consumers?: Meter[];
  /** Home consumption power in W. */
  homePower?: number;
  /** Configured grid operating point in W. Positive values maintain grid import. */
  residualPower?: number;
  /** Static grid export power limit in W used as optimizer constraint, 0 = disabled. An active HEMS curtailment takes precedence. */
  gridExportLimit?: number;
  /** Highest 15-min average grid import of the current month in W. */
  gridPeak?: number;
  /** Highest 15-min average grid import per day of the current month in W, starting with the 1st. */
  gridPeakDays?: (number | null)[];
  /** Floor in W of the grid import peak target, 0 = disabled. */
  gridPeakBaseline?: number;
  /** Active grid import target in W from baseline and month's peak, 0 = none or suspended by fast charging. */
  gridPeakTarget?: number;
  /** Percentile of the historic energy profiles used for demand prediction in %, e.g. 50 = median. Null uses the average. */
  profilePercentile?: number | null;
  /** Self-sufficiency of home consumption between 0 and 1, counting solar energy directly or via the home battery. */
  autarkyHome?: number;
  /** Self-sufficiency of charging between 0 and 1, counting solar energy directly or via the home battery. */
  autarkyLoadpoints?: number;
  /** Configured tariffs. Structure depends on configuration. */
  tariffs?: GenericConfigStatus;
  /** Current grid energy price per kWh in the configured currency. */
  tariffGrid?: number;
  /** Current grid export price per kWh in the configured currency. */
  tariffFeedIn?: number;
  /** Current grid CO₂ emissions in g/kWh. */
  tariffCo2?: number;
  /** Current cost of solar production per kWh in the configured currency. */
  tariffSolar?: number;
  /** Current energy price of home consumption per kWh. Solar at the feed-in price, home battery at the price of its stored energy. */
  tariffPriceHome?: number;
  /** Current energy price of charging per kWh. Solar at the feed-in price, home battery at the price of its stored energy. */
  tariffPriceLoadpoints?: number;
  /** Current CO₂ emissions of home consumption in g/kWh. Solar at zero, home battery at the CO₂ of its stored energy. */
  tariffCo2Home?: number;
  /** Current CO₂ emissions of charging in g/kWh. Solar at zero, home battery at the CO₂ of its stored energy. */
  tariffCo2Loadpoints?: number;
  /** Current outside temperature in °C. */
  tariffTemperature?: number;
  /** MQTT integration configuration. */
  mqtt?: MqttConfig;
  /** InfluxDB integration configuration. */
  influx?: InfluxConfig;
  /** Network configuration. */
  network?: Network;
  /** Home energy management system integration. */
  hems?: Hems;
  /** SMA Home Manager configuration. */
  shm?: ShmConfig;
  /** Sponsorship status. */
  sponsor?: Sponsor;
  /** EEBUS integration configuration and status. */
  eebus?: Eebus;
  /** Remote access configuration and connection status. */
  remote?: Remote;
  /** Modbus proxy configuration. */
  modbusproxy?: ModbusProxy[] | null;
  /** Messaging services configuration. Structure depends on configuration. */
  messaging?: GenericConfigStatus;
  /** Configured notification messages per event type. */
  messagingEvents?: MessagingEvents | null;
  /** Update interval of the control loop in seconds. */
  interval?: number;
  /** Load management circuits, keyed by circuit name. */
  circuits?: Record<string, Circuit>;
  /** Load management configuration. */
  circuitsConfig?: GenericConfigStatus;
  /** Battery buffer SoC in %. Energy above this level may be used for charging in smart mode. */
  bufferSoc?: number;
  /** Battery priority SoC in %. Home battery is charged first while below this level. */
  prioritySoc?: number;
  /** Battery buffer start SoC in %. Solar charging starts automatically above this level. */
  bufferStartSoc?: number;
  /** Home battery discharge is prevented during fast charging and planned charging. */
  batteryDischargeControl?: boolean;
  /** Home battery is allowed to discharge to the grid (experimental). */
  batteryGridDischarge?: boolean;
  /** Solar forecast is adjusted to real production data. */
  solarAdjusted?: boolean;
  /** Price or emission limit for charging the home battery from grid. */
  batteryGridChargeLimit?: number | null;
  /** Home battery is currently charged from grid. */
  batteryGridChargeActive?: boolean;
  /** Grid export price limit for discharging the home battery to the grid (experimental). */
  batteryGridDischargeLimit?: number | null;
  /** Home battery is currently discharged to the grid. */
  batteryGridDischargeActive?: boolean;
  /** A dynamic grid price or CO₂ forecast is configured. */
  smartCostAvailable?: boolean;
  /** Type of the smart charging limit, price based or emission based. */
  smartCostType?: SMART_COST_TYPE;
  /** A grid export tariff with forecast is configured. */
  smartFeedInPriorityAvailable?: boolean;
  /**
   * Time of the last energy history update.
   * @format date-time
   */
  historyUpdated?: string;
  /** Configured site title. */
  siteTitle?: string;
  /** Colors assigned to devices for consistent UI display. */
  deviceColors?: DeviceColorEntry[];
  /** Configured vehicles, keyed by vehicle name. */
  vehicles: Record<string, Vehicle>;
  /** Charging statistics over different time periods. */
  statistics?: Statistics;
  /** Authentication is disabled. */
  authDisabled?: boolean;
  /** Network services disabled by flag or environment variable. */
  disabledServices?: string[];
  /** Path of the evcc configuration file. */
  config?: string;
  /** Path of the evcc database. */
  database?: string;
  /** OCPP server configuration and connected stations. */
  ocpp?: Ocpp;
  /** OCPP forwarder rules and upstream connection status. */
  ocppforwarder?: OcppForwarder;
  /** OCPP report rules and upstream connection status. */
  ocppreport?: OcppReport;
  /** Battery optimizer is enabled. */
  optimizer?: boolean;
  /** Optimizer uses a custom OPTIMIZER_URI instead of optimizer.evcc.io. */
  optimizerSelfHosted?: boolean;
  /** What the optimizer controls instead of only advising: nothing, the home battery, or battery and loadpoints. */
  optimizerAutomatic?: OPTIMIZER_AUTOMATIC;
  /** Selected battery optimizer charging strategy. */
  optimizerChargingStrategy?: string;
  /** Available battery optimizer charging strategies. */
  optimizerChargingStrategies?: string[];
  /** Forecast uncertainty the optimizer hedges against. Null plans on the forecasts as they are. */
  optimizerRiskProfile?: RiskProfile | null;
  /** Built-in MCP server is enabled. */
  mcp?: boolean;
  /** Instance runs in demo mode. */
  demoMode?: boolean;
}

/** Configuration and runtime status of an integration. */
export interface ConfigStatus<C, S> {
  /** Static configuration. */
  config?: C;
  /** Runtime status. */
  status?: S;
  /** Source of the configuration, evcc.yaml file or database. */
  yamlSource?: YamlSource;
}

/** Configuration and runtime status of an integration. Structure depends on configuration. */
export interface GenericConfigStatus extends ConfigStatus<unknown, unknown> {}

/** Home energy management system integration. */
export interface Hems extends ConfigStatus<HemsConfig, HemsStatus> {}

export type YamlSource = "file" | "db" | undefined;

/** OCPP server configuration. */
export interface OcppConfig {
  /** Port the OCPP server listens on. */
  port: number;
}

/** A forwarding of an OCPP station to an upstream backend. A station can have several, at most one beyond reporting. */
export interface OcppForwarderRule {
  /** Station id to forward. */
  stationId: string;
  /** URL of the upstream OCPP backend. */
  upstreamUrl: string;
  /** What the upstream backend may do. */
  mode: OCPP_FORWARDER_MODE;
  /** Password for upstream authentication. Redacted. */
  password?: string;
  /** Station id used towards the upstream backend. */
  upstreamStationId?: string;
  /** Username for upstream authentication. */
  username?: string;
  /** Skip TLS certificate verification. */
  insecure?: boolean;
  /** CA certificate for TLS connections. */
  caCert?: string;
}

/** What an upstream backend may do with a station: receive its data, also approve and bill charging, or also send commands. */
export enum OCPP_FORWARDER_MODE {
  REPORT = "report",
  AUTHORIZE = "authorize",
  CONTROL = "control",
}

/** OCPP forwarder rules and upstream connection status. */
export interface OcppForwarder extends ConfigStatus<OcppForwarderRule[], OcppForwarderSession[]> {}

/** Connection status of one forwarding of an OCPP station. */
export interface OcppForwarderSession {
  /** Charger id. */
  chargerId: string;
  /** URL of the upstream OCPP backend. */
  upstreamUrl: string;
  /** Station id used towards the upstream backend. */
  upstreamStationId?: string;
  /** What the upstream backend may do. */
  mode: OCPP_FORWARDER_MODE;
  /** Connection to the upstream backend is established. */
  upstreamConnected: boolean;
  /** Last connection error. */
  error?: string;
}

/** A rule reporting a loadpoint's charging sessions to an upstream OCPP
 * backend (evcc-io/evcc#32989). One-way: evcc never accepts remote control
 * from the upstream. */
export interface OcppReportRule {
  /** Index of the loadpoint to report; identifies the rule. */
  loadpointId: number;
  /** Title of the loadpoint to report, display only. */
  loadpointTitle: string;
  /** URL of the upstream OCPP backend. */
  upstreamUrl: string;
  /** Station id presented to the upstream backend. */
  stationId?: string;
  /** ID tag presented to the upstream backend for Authorize/StartTransaction. */
  idTag?: string;
  /** Username for upstream authentication. */
  username?: string;
  /** Password for upstream authentication. Redacted. */
  password?: string;
  /** Skip TLS certificate verification. */
  insecure?: boolean;
  /** CA certificate for TLS connections. */
  caCert?: string;
}

/** OCPP report rules and upstream connection status. */
export interface OcppReport extends ConfigStatus<OcppReportRule[], OcppReportSession[]> {}

/** Connection status of an OCPP report rule. */
export interface OcppReportSession {
  /** Index of the loadpoint. */
  loadpointId: number;
  /** Loadpoint title, display only. */
  loadpointTitle: string;
  /** URL of the upstream OCPP backend. */
  upstreamUrl: string;
  /** Connection to the upstream backend is established. */
  upstreamConnected: boolean;
  /** Last connection error. */
  error?: string;
}

/** OCPP server status. */
export interface OcppStatus {
  /** Externally reachable URL of the OCPP server. */
  externalUrl?: string;
  /** Connection status per configured station. */
  stations: OcppStationStatus[];
}

/** OCPP server configuration and status. */
export interface Ocpp {
  /** OCPP server configuration. */
  config: OcppConfig;
  /** OCPP server status. */
  status: OcppStatus;
}

/** Connection status of an OCPP station. */
export interface OcppStationStatus {
  /** Station id. */
  id: string;
  /** Connection status. */
  status: OCPP_STATION_STATUS;
}

/** Connection status of an OCPP station. */
export enum OCPP_STATION_STATUS {
  UNKNOWN = "unknown",
  CONFIGURED = "configured",
  CONNECTED = "connected",
}

export interface Config {
  template?: string;
  title?: string;
  icon?: string;
  [key: string]: number | string | undefined;
}

/** A load management circuit limiting power and current of its assigned loadpoints. */
export interface Circuit {
  /** Circuit name used as configuration reference. */
  name?: string;
  /** Circuit title for UI display. */
  title?: string;
  /** Circuit icon name for UI display. */
  icon?: string;
  /** Name of the parent circuit. */
  parent?: string;
  /** Current power in W. */
  power: number;
  /** Current in A. */
  current?: number;
  /** Maximum allowed power in W. */
  maxPower?: number;
  /** Maximum allowed current in A. */
  maxCurrent?: number;
}

export interface Entity<C = never> {
  name: string;
  type: string;
  id: number;
  config: Config | C;
  deviceDisable?: boolean;
  deprecated?: boolean;
}

export enum ConfigType {
  Template = "template",
  Custom = "custom",
  Heatpump = "heatpump",
  SwitchSocket = "switchsocket",
  SgReady = "sgready",
  SgReadyRelay = "sgready-relay",
  SgReadyBoost = "sgready-boost", // deprecated
}

export type ConfigVehicle = Entity;
export type ConfigMessenger = Entity;

export interface ConfigCurtailer extends Entity {
  deviceTitle?: string;
}

export interface ConfigHems extends Entity {
  deviceProduct?: string;
}

// Configuration-specific types for device setup/configuration contexts
export interface ConfigCharger extends Omit<Entity, "type"> {
  deviceProduct: string;
  type: ConfigType;
}

export interface ConfigTempSensor extends Entity {
  deviceProduct: string;
}

export interface ConfigMeter extends Entity {
  deviceProduct: string;
  deviceTitle?: string;
  deviceIcon?: string;
}

export interface ConfigCircuit extends Entity<{
  maxcurrent?: number;
  maxpower?: number;
  meter?: string;
  parent: string;
  title?: string;
}> {
  deviceProduct: string;
  deviceTitle?: string;
  type: ConfigType;
}

export interface LoadpointThreshold {
  delay: number;
  threshold: number;
}

/** Demand forecast strategy of a heating loadpoint. */
export type DemandPredictor = "daily" | "weekday" | "temperature";

export interface ConfigLoadpoint {
  id?: number;
  name?: string;
  disable?: boolean;
  charger: string;
  meter: string;
  tempSensor: string;
  vehicle: string;
  title: string;
  defaultMode: string;
  priority: number;
  phasesConfigured: number;
  minCurrent: number;
  maxCurrent: number;
  smartCostLimit: number | null;
  planEnergy?: number;
  planTime?: string;
  planStrategy?: PlanStrategy;
  limitEnergy?: number;
  limitSoc?: number;
  minSoc?: number;
  demandPredictor?: DemandPredictor;
  circuit?: string;
  thresholds: {
    enable: LoadpointThreshold;
    disable: LoadpointThreshold;
  };
  soc: {
    poll: {
      mode: string;
      interval: number;
    };
    estimate: boolean;
  };
  ui: LoadpointUi;
}

/** Display-only UI settings of a loadpoint. */
export interface LoadpointUi {
  /** Lower bound of the temperature scale for heating devices, in degrees. */
  minTemp: number;
  /** Upper bound of the temperature scale for heating devices, in degrees. */
  maxTemp: number;
}

/** Type of the smart charging limit. */
export enum SMART_COST_TYPE {
  CO2 = "co2",
  PRICE_DYNAMIC = "pricedynamic",
  PRICE_FORECAST = "priceforecast",
  PRICE_STATIC = "pricestatic",
}

export enum LENGTH_UNIT {
  KM = "km",
  MILES = "mi",
}

export enum TIME_FORMAT {
  H12 = "12",
  H24 = "24",
}

/** A charging location with a charger, an optional dedicated meter and an optional vehicle. */
export interface Loadpoint {
  /** Unique loadpoint identifier used in API routes and configuration. */
  name: string;
  /** Always charge state. Smart mode charges continuously at least at minimum power. */
  alwaysCharge: ALWAYS_CHARGE;
  /** Battery boost is active. When enabled, home battery power is used for fast charging. */
  batteryBoost: boolean;
  /** Charging current per phase in A. */
  chargeCurrents?: number[];
  /** Duration of the current charging session in seconds. */
  chargeDuration: number;
  /** Current charging power in W. */
  chargePower: number;
  /** Estimated remaining charging time in seconds. */
  chargeRemainingDuration?: number;
  /** Estimated remaining energy in Wh. */
  chargeRemainingEnergy?: number;
  /** Total energy imported by the charge meter in kWh. */
  chargeTotalImport?: number;
  /** Charging voltage per phase in V. */
  chargeVoltages?: number[];
  /** Energy charged in the current charging session in Wh. */
  chargedEnergy: number;
  /** The connected vehicle is not identified automatically by its status. */
  chargerFeatureAutodetectDisabled: boolean;
  /** Values are averaged. */
  chargerFeatureAverage: boolean;
  /** Values are cached. */
  chargerFeatureCacheable: boolean;
  /** The climater state of the connected vehicle is ignored for charge control. */
  chargerFeatureClimaterDisabled: boolean;
  /** Charger only supports full ampere steps for current control. */
  chargerFeatureCoarseCurrent: boolean;
  /** Charger is a heating device where disabled means normal operation. */
  chargerFeatureContinuous: boolean;
  /** Heating device demand forecast uses daily average profile scaled by outdoor temperature. */
  chargerFeatureDemandTemperature: boolean;
  /** Heating device demand forecast uses same-weekday average over past 4 weeks. */
  chargerFeatureDemandWeekday: boolean;
  /** Charger is a heating device. SoC values represent temperature in degrees. */
  chargerFeatureHeating: boolean;
  /** Charger is an always-connected device without vehicles and charging sessions, like a heat pump. */
  chargerFeatureIntegratedDevice: boolean;
  /** The connected vehicle only provides data while charging. */
  chargerFeatureOffline: boolean;
  /** Vehicle API calls are retried on failure. */
  chargerFeatureRetryable: boolean;
  /** The connected vehicle pushes data updates instead of being polled. */
  chargerFeatureStreaming: boolean;
  /** Charger is a switchable device without current control, like a heat pump or switch socket. */
  chargerFeatureSwitchDevice: boolean;
  /** No wake-up calls are sent to the connected vehicle. */
  chargerFeatureWakeUpDisabled: boolean;
  /** The connected vehicle may need a short welcome charge to start communicating. */
  chargerFeatureWelcomeCharge: boolean;
  /** Charger icon name for UI display. */
  chargerIcon: string | null;
  /** Charger supports automatic switching between 1-phase and 3-phase charging. */
  chargerPhases1p3p: boolean;
  /** Charger is physically connected with a single phase. */
  chargerSinglePhase: boolean;
  /** Reason why the charger is waiting, like a pending authorization or a required disconnect. */
  chargerStatusReason?: CHARGER_STATUS_REASON | null;
  /** A vehicle is connected and charging. */
  charging: boolean;
  /** A vehicle is connected to the charger. */
  connected: boolean;
  /** Duration since the vehicle was connected, in seconds. */
  connectedDuration: number;
  /** Loadpoint is disabled via configuration. */
  disabled?: boolean;
  /** Delay before charging stops in smart mode, in seconds. */
  disableDelay: number;
  /** Grid draw power above which charging stops in smart mode, in W. */
  disableThreshold: number;
  /** Currently applied SoC limit in %. */
  effectiveLimitSoc: number;
  /** Currently applied maximum charging current in A. */
  effectiveMaxCurrent: number;
  /** Currently applied minimum charging current in A. */
  effectiveMinCurrent: number;
  /** Currently applied minimum SoC in %. */
  effectiveMinSoc: number;
  /** Id of the currently applied charging plan. Zero if no plan is active. */
  effectivePlanId: number;
  /** SoC goal in % of the currently applied charging plan. */
  effectivePlanSoc: number;
  /**
   * Target time of the currently applied charging plan.
   * @format date-time
   */
  effectivePlanTime: string | null;
  /** Currently applied charging plan strategy. */
  effectivePlanStrategy: PlanStrategy;
  /** Currently applied priority. */
  effectivePriority: number;
  /** Delay before charging starts in smart mode, in seconds. */
  enableDelay: number;
  /** Available surplus power above which charging starts in smart mode, in W. */
  enableThreshold: number;
  /** Charger is currently allowed to charge. */
  enabled: boolean;
  /** Session energy limit in kWh. Zero means no limit. */
  limitEnergy: number;
  /** Session SoC limit in %. Zero means no limit. */
  limitSoc: number;
  /** Maximum charging current in A. */
  maxCurrent: number;
  /** Minimum charging current in A. */
  minCurrent: number;
  /** Minimum SoC in %. Vehicle is fast-charged until this level is reached. */
  minSoc: number;
  /** Vehicle SoC is below the configured minimum SoC. */
  minSocNotReached: boolean;
  /** Charging behavior. */
  mode: CHARGE_MODE;
  /** Current offered to the vehicle in A. */
  offeredCurrent: number;
  /** Optimizer decides start/stop for this loadpoint, replacing the price limits. */
  optimizerControlled: boolean;
  /** Pending phase switching action in smart mode. */
  phaseAction: PHASE_ACTION;
  /** Remaining time until the pending phase switching action executes, in seconds. */
  phaseRemaining: number;
  /** Number of phases expected to be used for charging. */
  phasesActive: number;
  /** Configured phase mode. 0 is automatic switching, 1 and 3 select a fixed phase count. */
  phasesConfigured: number;
  /** Time slots of the current charging plan. */
  plan: Rate[] | null;
  /** The current time slot is an active charging slot of the plan. */
  planActive: boolean;
  /** Energy goal of the charging plan in kWh. */
  planEnergy: number;
  /** Duration in seconds the charging plan is projected to miss its target time. */
  planOverrun: number;
  /** Charging plan strategy. */
  planStrategy: PlanStrategy;
  /**
   * Projected end of the charging plan. End of the last planned slot.
   * @format date-time
   */
  planProjectedEnd: string | null;
  /**
   * Projected start of the charging plan. Start of the earliest planned slot.
   * @format date-time
   */
  planProjectedStart: string | null;
  /**
   * Target time of the charging plan.
   * @format date-time
   */
  planTime: string | null;
  /** Priority for surplus distribution. Higher number means higher priority. */
  priority: number;
  /** Pending charge start or stop action in smart mode. */
  pvAction: PV_ACTION;
  /** Remaining time until the pending charge start or stop action executes, in seconds. */
  pvRemaining: number;
  /** Energy stats of the last 24 hours. */
  last24h?: PeriodStats;
  /** Energy stats of the last 7 days. */
  last7d?: PeriodStats;
  /** Average CO₂ emissions of the current charging session in g/kWh. */
  sessionCo2PerKWh: number | null;
  /** Energy charged in the current charging session in Wh. */
  sessionEnergy: number;
  /** Total cost of the current charging session in the configured currency. */
  sessionPrice: number | null;
  /** Average energy price of the current charging session per kWh in the configured currency. */
  sessionPricePerKWh: number | null;
  /** Share of solar energy in the current charging session in %. */
  sessionSolarPercentage: number;
  /** Fast charging with cheap or clean grid energy is currently active. */
  smartCostActive: boolean;
  /** Price or emission limit for fast charging with grid energy. */
  smartCostLimit: number | null;
  /**
   * Start of the next fast charging period with cheap or clean grid energy.
   * @format date-time
   */
  smartCostNextStart: string | null;
  /** Charging pause for prioritized feed-in is currently active. */
  smartFeedInPriorityActive: boolean;
  /** Feed-in rate limit above which charging is paused. */
  smartFeedInPriorityLimit: number | null;
  /**
   * Start of the next charging pause for prioritized feed-in.
   * @format date-time
   */
  smartFeedInPriorityNextStart: string | null;
  /** Required solar share. Usually 0 to 1; values outside that range are possible via API for special cases. */
  solarShare: number;
  /** Charging suggestion from the battery optimizer. */
  suggestion?: LoadpointSuggestion | null;
  /** Loadpoint title for UI display. */
  title: string;
  /** Energy used since midnight in Wh. */
  todayEnergy?: number;
  /** Climater of the connected vehicle is active. */
  vehicleClimaterActive: boolean | null;
  /** Automatic vehicle detection is running. */
  vehicleDetectionActive: boolean;
  /** SoC limit configured in the vehicle itself, in %. */
  vehicleLimitSoc: number;
  /** Unique name of the connected vehicle. Empty for guest vehicles. */
  vehicleName: string;
  /** Odometer reading of the connected vehicle in km. */
  vehicleOdometer: number;
  /** Range of the connected vehicle in km. */
  vehicleRange: number;
  /** Charge level of the connected vehicle in %. Temperature in degrees for heating devices. */
  vehicleSoc: number;
  /** Title of the connected vehicle for UI display. */
  vehicleTitle: string;
  /** A short welcome charge is active to enable vehicle communication. */
  vehicleWelcomeActive: boolean;
  /** SoC limit for battery boost in %. */
  batteryBoostLimit: number;
  /** Display-only UI settings. */
  ui?: LoadpointUi;
}

/** Energy stats of a loadpoint over a period, attributed per 15-minute slot like the energy page. */
export interface PeriodStats {
  /** Energy used in Wh. */
  energy: number;
  /** Energy from solar in Wh. */
  pvEnergy: number;
  /** Energy from the home battery in Wh. */
  batteryEnergy: number;
  /** Average energy price per kWh in the configured currency. */
  pricePerKWh: number | null;
  /** Total cost in the configured currency. */
  price: number | null;
}

export interface UiLoadpoint extends Loadpoint {
  // Derived/computed fields for UI display
  id: string;
  displayTitle: string;
  icon: string;
  order: number | null;
  visible: boolean;
  lastSmartCostLimit: number | undefined;
  lastSmartFeedInPriorityLimit: number | undefined;
  range: number;
  vehicleRange: number;
  vehicleSoc: number;
  capacity: number;
  vehicleKnown: boolean;
  vehicleHasSoc: boolean;
  socBasedCharging: boolean;
  socBasedPlanning: boolean;
  sessionInfo: SessionInfoKey | undefined;
  rangePerSoc: number | undefined;
  socPerKwh: number;
  vehicleNotReachable: boolean;
}

export enum THEME {
  AUTO = "auto",
  LIGHT = "light",
  DARK = "dark",
}

/** Grid connection, with or without neutral conductor. */
export enum GRID_CONNECTION {
  THREE_PHASE_FOUR_WIRE = "3p4w",
  THREE_PHASE_THREE_WIRE = "3p3w",
}

/** Currency in ISO 4217 format. */
export enum CURRENCY {
  AUD = "AUD",
  BGN = "BGN",
  BRL = "BRL",
  CAD = "CAD",
  CHF = "CHF",
  CNY = "CNY",
  CZK = "CZK",
  EUR = "EUR",
  GBP = "GBP",
  HUF = "HUF",
  ILS = "ILS",
  JPY = "JPY",
  NZD = "NZD",
  NOK = "NOK",
  PLN = "PLN",
  RON = "RON",
  USD = "USD",
  DKK = "DKK",
  SEK = "SEK",
  ZAR = "ZAR",
  TRY = "TRY",
  MYR = "MYR",
  THB = "THB",
  BYN = "BYN",
  UAH = "UAH",
  RUB = "RUB",
  KZT = "KZT",
}

/** ISO 3166-1 alpha-2 country codes, names resolved via Intl.DisplayNames. */
export const COUNTRIES =
  "AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW".split(
    " "
  );

export enum ICON_SIZE {
  XS = "xs",
  S = "s",
  M = "m",
  L = "l",
  XL = "xl",
}

/** Charging mode. */
export enum CHARGE_MODE {
  OFF = "off",
  SMART = "smart",
  NOW = "now",
}

export enum OPTIMIZER_AUTOMATIC {
  OFF = "off",
  BATTERY = "battery",
  FULL = "full",
}

/** Always charge state. Smart mode charges continuously at least at minimum power. */
export enum ALWAYS_CHARGE {
  OFF = "off",
  ON = "on",
  ONCE = "once",
}

/** Battery operation mode. */
export enum BATTERY_MODE {
  UNKNOWN = "unknown",
  NORMAL = "normal",
  HOLDDISCHARGE = "holddischarge",
  CHARGE = "charge",
  HOLDCHARGE = "holdcharge",
  DISCHARGE = "discharge",
}

export enum PHASES {
  AUTO = 0,
  ONE_PHASE = 1,
  TWO_PHASES = 2,
  THREE_PHASES = 3,
}

/** Pending phase switching action in smart mode. */
export enum PHASE_ACTION {
  INACTIVE = "inactive",
  SCALE_1P = "scale1p",
  SCALE_3P = "scale3p",
}

/** Pending charge start or stop action in smart mode. */
export enum PV_ACTION {
  INACTIVE = "inactive",
  ENABLE = "enable",
  DISABLE = "disable",
}

/** Reason why the charger is waiting. */
export enum CHARGER_STATUS_REASON {
  UNKNOWN = "unknown",
  WAITING_FOR_AUTHORIZATION = "waitingforauthorization",
  DISCONNECT_REQUIRED = "disconnectrequired",
  WAITING_FOR_CHARGER = "waitingforcharger",
}

export enum LOADPOINT_TYPE {
  CHARGING = "charging",
  HEATING = "heating",
}

export type LoadpointType = ValueOf<typeof LOADPOINT_TYPE>;

export type SessionInfoKey =
  | "remaining"
  | "finished"
  | "duration"
  | "solar"
  | "avgPrice"
  | "price"
  | "emission"
  | "co2"
  | `${SessionInfoPeriod}${SessionInfoPeriodValue}`;

export type SessionInfoPeriod = "last24h" | "last7d";

export type SessionInfoPeriodValue = "Energy" | "Solar" | "AvgPrice" | "Price";

/** Sponsorship status. */
export interface SponsorStatus {
  /** Name of the sponsor. */
  name?: string;
  /**
   * Expiry time of the sponsor token.
   * @format date-time
   */
  expiresAt?: string;
  /** Sponsor token expires soon. */
  expiresSoon?: boolean;
  /** Sponsor token. Redacted. */
  token?: string;
  /** Hardware sponsorship. */
  hardware?: boolean;
}

/** Sponsorship status. */
export interface Sponsor extends ConfigStatus<unknown, SponsorStatus> {}

export type VehicleOption = {
  key?: string | null;
  name: string | null;
};

/** Serial baud rate. */
export enum MODBUS_BAUDRATE {
  _1200 = 1200,
  _9600 = 9600,
  _19200 = 19200,
  _38400 = 38400,
  _57600 = 57600,
  _115200 = 115200,
}

export enum MODBUS_TYPE {
  RS485_SERIAL = "rs485serial",
  RS485_TCPIP = "rs485tcpip",
  TCPIP = "tcpip",
  UDP = "udp",
  UDP_MBAP = "udpmbap",
}

/** Serial communication parameters. */
export enum MODBUS_COMSET {
  _8N1 = "8N1",
  _8E1 = "8E1",
  _8N2 = "8N2",
}

/** How the Modbus proxy handles write requests. */
export enum MODBUS_PROXY_READONLY {
  FALSE = "false",
  TRUE = "true",
  DENY = "deny",
}

export enum MODBUS_CONNECTION {
  TCPIP = "tcpip",
  SERIAL = "serial",
}

export enum MODBUS_PROTOCOL {
  TCP = "tcp",
  RTU = "rtu",
  UDP = "udp",
  RTU_UDP = "rtuudp",
}

/** A TLS certificate key pair. */
export type Certificate = {
  /** Public certificate in PEM format. */
  public: string;
  /** Private key in PEM format. Redacted. */
  private: string;
};

/** Remote access configuration and connection status. */
export interface Remote extends ConfigStatus<RemoteConfig, RemoteStatus> {}

/** Remote access configuration. */
export type RemoteConfig = {
  /** Remote access is enabled. */
  enabled: boolean;
};

/** Remote access connection status. */
export type RemoteStatus = {
  /** Connection to the remote access server is established. */
  connected: boolean;
  /** Remote access URL. */
  url?: string;
  /** Remote login attempts are currently blocked by the rate limiter. */
  loginBlocked: boolean;
  /** Last remote activity per client, keyed by username. RFC3339 timestamps. */
  lastSeen?: Record<string, string>;
  /** Last connection error. */
  error?: string;
};

export type RemoteClient = {
  username: string;
  createdAt: string;
  expiresAt?: string;
};

export type RemoteClientCreated = RemoteClient & {
  password: string;
};

/** EEBUS integration configuration and status. */
export interface Eebus extends ConfigStatus<EebusConfig, EebusStatus> {}

/** EEBUS integration configuration. */
export type EebusConfig = {
  /** URI the EEBUS service listens on. */
  uri?: string;
  /** Port the EEBUS service listens on. */
  port: number;
  /** SHIP id. */
  shipid: string;
  /** Network interfaces the EEBUS service uses. */
  interfaces?: string[];
  /** TLS certificate. */
  certificate?: Certificate;
};

/** EEBUS runtime status. */
export type EebusStatus = {
  /** SKI (subject key identifier) used for pairing. */
  ski: string;
  /** QR code payload for pairing. */
  qr?: string;
};

export type EebusPairing = {
  ski: string;
  shipID: string;
  source: "paired" | "ski";
};

/** A Modbus proxy forwarding requests to a physical device. */
export type ModbusProxy = {
  /** Port the proxy listens on. */
  port: number;
  /** How write requests are handled. */
  readonly: MODBUS_PROXY_READONLY;
  /** Connection settings of the physical device. */
  settings: ModbusProxySettings;
};

/** Configured notification messages, keyed by event type. */
export type MessagingEvents = Record<MESSAGING_EVENTS, MessagingEvent>;

export enum MESSAGING_EVENTS {
  START = "start",
  STOP = "stop",
  CONNECT = "connect",
  DISCONNECT = "disconnect",
  SOC = "soc",
  GUEST = "guest",
  ASLEEP = "asleep",
  PLANOVERRUN = "planoverrun",
  SUGGESTION = "suggestion",
}

/** A configured notification message. */
export interface MessagingEvent {
  /** Message title template. */
  title: string;
  /** Message body template. */
  msg: string;
  /** Notifications for this event are disabled. */
  disabled: boolean;
}

/** Connection settings of a Modbus device. */
export interface ModbusProxySettings {
  /** Device address for TCP connections. */
  uri?: string;
  /** Use RTU protocol over TCP. */
  rtu?: boolean;
  /** Serial device path. */
  device?: string;
  /** Serial baud rate. */
  baudrate?: MODBUS_BAUDRATE;
  /** Serial communication parameters. */
  comset?: MODBUS_COMSET;
}

export interface Notification {
  message: string;
  time: Date;
  level: string;
  area?: string;
  lp: number;
  count: number;
}

/** Measurement data of a single meter. */
export interface Meter {
  /** Config id of the meter. Unset for meters defined in evcc.yaml. */
  id?: number;
  /** Unique device name of the meter. */
  name?: string;
  /** Current power in W. */
  power: number;
  /** Meter title for UI display. */
  title?: string;
  /** Meter icon name for UI display. */
  icon?: string;
  /** Total energy in kWh. */
  energy?: number;
  /** Total exported energy in kWh. */
  returnEnergy?: number;
  /** Power per phase in W. */
  powers?: number[];
  /** Current per phase in A. */
  currents?: number[];
  /** Voltage per phase in V. */
  voltages?: number[];
}

/** Projected home battery charge levels based on the solar and price forecast. */
export interface BatteryForecast {
  /** Projected highest charge level. */
  highest?: BatteryForecastPoint;
  /** Projected lowest charge level. */
  lowest?: BatteryForecastPoint;
}

/** A projected home battery charge level at a point in time. */
export interface BatteryForecastPoint {
  /** Projected charge level in %. */
  soc: number;
  /**
   * Time of the projected charge level.
   * @format date-time
   */
  time: string;
  /** The projection hits the upper or lower battery limit. */
  limit?: boolean;
}

/** Home battery state. Aggregated across all battery meters. */
export interface Battery {
  /** Current battery power in W. Positive means discharging, negative means charging. */
  power: number;
  /** Total battery capacity in kWh. */
  capacity: number;
  /** Charge level in %. Weighted by capacity across all batteries. */
  soc: number;
  /** Total discharged energy in kWh. */
  energy?: number;
  /** Total charged energy in kWh. */
  returnEnergy?: number;
  /** Measurement data per battery meter. */
  devices?: BatteryMeter[];
  /** Projected charge levels based on the solar and price forecast. */
  forecast?: BatteryForecast;
  /** Average price of the stored energy per kWh, in the configured currency. Derived from how the battery was charged. */
  price?: number;
  /** Average CO₂ emissions of the stored energy in g/kWh. Derived from how the battery was charged. */
  co2?: number;
  /** Share of solar energy in the stored energy, between 0 and 1. Derived from how the battery was charged. */
  pvShare?: number;
}

/** Battery optimizer suggestion for a home battery. */
export interface BatterySuggestion {
  /** Suggested operation mode. */
  action: "normal" | "holddischarge" | "charge" | "holdcharge" | "discharge";
  /** Recommended charge power in W. */
  charge?: number;
  /** Recommended discharge power in W. */
  discharge?: number;
  /** Planned site grid flow of the slot in W, positive means import. */
  grid?: number;
  /** Suggestion differs from the current operating mode. */
  actionable?: boolean;
}

/** Battery optimizer suggestion for a loadpoint. */
export interface LoadpointSuggestion {
  /** Suggested charging action. */
  action: "charge" | "stop";
  /** Recommended charge power in W. */
  charge?: number;
  /** Recommended discharge power in W. */
  discharge?: number;
  /** Planned site grid flow of the slot in W, positive means import. */
  grid?: number;
  /** Planned home battery discharge feeding the site in W. */
  batteryDischarge?: number;
  /** Planned home battery charge in W. */
  batteryCharge?: number;
  /** Suggestion differs from the current operating mode. */
  actionable?: boolean;
}

/** Measurement data of a single home battery meter. */
export interface BatteryMeter extends Meter {
  /** Charge level in %. */
  soc: number;
  /** Battery supports external control of its operation mode. */
  controllable: boolean;
  /** Battery modes supported by the device. */
  modes?: string[];
  /** Battery capacity in kWh. Zero when not specified. */
  capacity: number;
  /** Minimum soc (reserve) in % as configured on the device. */
  minSoc?: number;
  /** Maximum soc (charge limit) in % as configured on the device. */
  maxSoc?: number;
  /** Round trip efficiency (0-1) that battery price and optimizer calculate with: metered, at most 0.9, or the default 0.9. */
  efficiency?: number;
  /** Battery optimizer suggestion. */
  suggestion?: BatterySuggestion;
}

/** A repeating charging plan. */
export interface RepeatingPlan {
  /** Weekdays the plan is active. 0 is Sunday, 6 is Saturday. */
  weekdays: number[];
  /** Target time in HH:MM format, in the time zone of the `timezone` state. */
  time: string;
  /** SoC goal in %. */
  soc: number;
  /** Plan is active. */
  active: boolean;
}

export interface PlanWrapper {
  planId: number;
  planTime: Date;
  duration: number;
  plan: Rate[] | null;
  power: number;
  optimizer?: boolean;
}

export interface PlanResponse {
  status: number;
  data: PlanWrapper;
}

/** Charging plan with a fixed target time and a SoC or energy goal. */
export type StaticPlan = StaticSocPlan | StaticEnergyPlan;

/** Charging plan with a SoC goal. */
export interface StaticSocPlan {
  /** SoC goal in %. */
  soc: number;
  /** Target time. */
  time: Date;
}

/** Charging plan with an energy goal. */
export interface StaticEnergyPlan {
  /** Energy goal in kWh. */
  energy: number;
  /** Target time. */
  time: Date;
}

/** Forecast uncertainty the optimizer hedges against. */
export interface RiskProfile {
  /** Share of the solar forecast a slot may fall short of, between 0 and 1. */
  solar: number;
  /** Share of the demand forecast a slot may exceed, between 0 and 1. */
  demand: number;
  /** 15min slots per day that deviate adversely, above 0 up to 96. */
  budget: number;
}

/** Charging plan strategy. */
export interface PlanStrategy {
  /** Force continuous charging without gaps. */
  continuous: boolean;
  /** Duration of uninterrupted charging directly before the target time, in seconds. */
  precondition: number;
}

/** A configured vehicle. */
export interface Vehicle {
  /** Unique vehicle name used in API routes and configuration. */
  name?: string;
  /** Charge mode applied when the vehicle connects. */
  mode?: CHARGE_MODE | "";
  /** Always charge state applied when the vehicle connects. */
  alwaysCharge?: ALWAYS_CHARGE | "";
  /** Minimum SoC in %. Vehicle is fast-charged until this level is reached. */
  minSoc?: number;
  /** SoC limit in %. Charging stops when reached. */
  limitSoc?: number;
  /** Charging plan with a fixed target time and SoC or energy goal. */
  plan?: StaticPlan;
  /** Repeating charging plans. */
  repeatingPlans: RepeatingPlan[] | null;
  /** Charging plan strategy. */
  planStrategy: PlanStrategy;
  /** Vehicle title for UI display. */
  title: string;
  /** Feature flags of the vehicle implementation. */
  features?: string[];
  /** Usable battery capacity in kWh. */
  capacity?: number;
  /** Learned charge efficiency, 0.9 means 90%. Above 1 if the configured capacity is too high, missing until learned. */
  efficiency?: number;
  /** Maximum number of phases supported by the vehicle. Zero means unknown. */
  phases?: number;
  /** Vehicle icon name for UI display. */
  icon?: string;
}

export type Timeout = ReturnType<typeof setInterval> | null;

export interface VehicleStatus {
  message: string;
  type?: string;
}

export interface Tariff {
  rates: Rate[];
  lastUpdate: Date;
}

/** A time slot with an associated price or emission value. */
export interface Rate {
  /** Start of the time slot. */
  start: Date;
  /** End of the time slot. */
  end: Date;
  /** Price per kWh in the configured currency or emissions in g/kWh. */
  value: number;
  /** Predicted value that may still be replaced by an actual one. */
  estimate?: boolean;
}

export interface Slot {
  day: string;
  value?: number;
  start: Date;
  end: Date;
  charging: boolean;
  toLate?: boolean | null;
  warning?: boolean | null;
  isTarget?: boolean | null;
  selectable?: boolean | null;
}

/** A forecast time slot as [start, end, value] array. Start and end are unix seconds. Value unit depends on the forecast type. A trailing 1 marks an estimate. */
export type ForecastSlot = [number, number, number] | [number, number, number, 1];

/** A forecast value at a point in time as [ts, val] array. ts is unix seconds, val is power in W. */
export type TimeseriesEntry = [number, number];

/** Expected solar production energy of a day. */
export interface EnergyByDay {
  /** Start of the day in unix seconds. */
  ts: number;
  /** Expected production energy in Wh. Today counts from now on. */
  energy: number;
  /** Forecast data reaches the end of the day. */
  complete: boolean;
}

/** Solar production forecast per day. */
export interface SolarDetails {
  /** Correction factor applied to the forecast based on past production. */
  scale?: number;
  /** Expected production per day, starting today. Adjusted to real production data if enabled. */
  days?: EnergyByDay[];
}

/** Price, CO₂ and solar production forecasts. */
export interface Forecast {
  /** Grid price forecast. Price per kWh in the configured currency per time slot. */
  grid?: ForecastSlot[];
  /** CO₂ emission forecast in g/kWh per time slot. */
  co2?: ForecastSlot[];
  /** Solar production forecast. Expected power over time. Adjusted to real production data if enabled. */
  solar?: TimeseriesEntry[];
  /** Solar production forecast per day. */
  solarDetails?: SolarDetails;
  /** Charging cost forecast used by the plan optimizer per time slot. */
  planner?: ForecastSlot[];
  /** Grid export price forecast. Price per kWh in the configured currency per time slot. */
  feedin?: ForecastSlot[];
  /** Temperature forecast in °C per time slot. */
  temperature?: ForecastSlot[];
}

// Ui* variants of the forecast wire types, expanded to objects with unix
// milliseconds by expandForecast in utils/forecast

export interface UiTimeseriesEntry {
  ts: number;
  val: number;
}

export interface UiForecastSlot {
  start: number;
  end: number;
  value: number;
  estimate?: boolean;
}

export interface UiSolarDetails extends SolarDetails {
  timeseries?: UiTimeseriesEntry[];
}

export interface UiForecast {
  grid?: UiForecastSlot[];
  co2?: UiForecastSlot[];
  solar?: UiSolarDetails;
  planner?: UiForecastSlot[];
  feedin?: UiForecastSlot[];
  temperature?: UiForecastSlot[];
}

export interface ServiceOption {
  value: string;
  label?: string;
  hint?: string;
  match?: boolean;
  used?: boolean;
}

export type ServiceValue = string | ServiceOption;

export interface SelectOption<T> {
  name: string;
  value: T;
  count?: number;
  disabled?: boolean;
  group?: string;
}

export type DeviceType =
  | "charger"
  | "meter"
  | "vehicle"
  | "loadpoint"
  | "messenger"
  | "tariff"
  | "hems"
  | "circuit"
  | "curtailer"
  | "tempsensor";
export type MeterType =
  | "grid"
  | "pv"
  | "battery"
  | "charge"
  | "aux"
  | "ext"
  | "consumer"
  | "circuit";
export type MeterTemplateUsage = "grid" | "pv" | "battery" | "charge" | "aux";
export type TariffType = "grid" | "feedIn" | "co2" | "planner" | "solar" | "temperature";

// see https://stackoverflow.com/a/54178819
type Omit<T, K extends keyof T> = Pick<T, Exclude<keyof T, K>>;
export type PartialBy<T, K extends keyof T> = Omit<T, K> & Partial<Pick<T, K>>;

export interface SiteConfig {
  grid: string;
  pv: string[];
  battery: string[];
  title: string;
  aux: string[] | null;
  ext: string[] | null;
  consumer: string[] | null;
  curtail: string[] | null;
}

export type ValueOf<T> = T[keyof T];

// EvOpt interfaces matching OpenAPI spec exactly
export interface EvOpt {
  updated: string;
  req: OptimizationInput;
  res: OptimizationResult;
  details: OptimizationDetails;
  hosted: boolean;
}

// last plan explanation, plan is the updated time of the explained plan
export interface EvOptExplanation {
  explanation: string;
  created: string;
  plan: string;
}

// Request payload for /optimize/charge-schedule
export interface OptimizationInput {
  batteries: BatteryConfig[]; // Battery configurations
  time_series: TimeSeries; // Time series data
  eta_c?: number; // Charging efficiency (0-1), default 0.95
  eta_d?: number; // Discharging efficiency (0-1), default 0.95
  M?: number; // Big M value for MILP constraints
}

// Battery configuration
export interface BatteryConfig {
  s_min: number; // Min state of charge (Wh)
  s_max: number; // Max state of charge (Wh)
  s_initial: number; // Initial state of charge (Wh)
  c_min: number; // Min charge power (W)
  c_max: number; // Max charge power (W)
  d_max: number; // Max discharge power (W)
  p_a: number; // Energy value per Wh at end
  eta_c?: number; // Charging efficiency (0-1), default from request
  eta_d?: number; // Discharging efficiency (0-1), default from request
  charge_from_grid?: boolean; // Can charge from grid
  discharge_to_grid?: boolean; // Can discharge to grid
  p_demand?: number[]; // Min charge demand per step (Wh)
  s_goal?: number[]; // Goal state of charge per step (Wh)
}

// Time series data
export interface TimeSeries {
  dt: number[]; // Duration per time step (seconds)
  gt: number[]; // Household demand per step (Wh)
  ft: number[]; // Energy generation forecast per step (Wh)
  p_N: number[]; // Grid import price per step (currency/Wh)
  p_E: number[]; // Grid export price per step (currency/Wh)
}

// Solver status enum
export enum OptimizationStatus {
  OPTIMAL = "Optimal",
  FEASIBLE = "Feasible",
  INFEASIBLE = "Infeasible",
  UNBOUNDED = "Unbounded",
  UNDEFINED = "Undefined",
  NOT_SOLVED = "Not Solved",
}

// Flow direction enum
export enum FlowDirection {
  IMPORT = 0, // Import from grid
  EXPORT = 1, // Export to grid
}

// Response from /optimize/charge-schedule
export interface OptimizationResult {
  status: OptimizationStatus; // Solver status
  objective_value: number | null; // Economic benefit (null if not optimal)
  batteries: BatteryResult[]; // Results per battery
  grid_import: number[]; // Grid import per step (Wh)
  grid_export: number[]; // Grid export per step (Wh)
  flow_direction: FlowDirection[]; // Flow direction per step (0=import, 1=export)
}

// Battery optimization results
export interface BatteryResult {
  charging_power: number[]; // Charging energy per step (Wh)
  discharging_power: number[]; // Discharging energy per step (Wh)
  state_of_charge: number[]; // State of charge at the end of each step (Wh)
}

// Battery detail information for optimization
export interface BatteryDetail {
  type: "vehicle" | "battery"; // Type of battery
  title: string; // Display title
  name: string; // Internal name/identifier
  capacity: number; // Battery capacity (kWh)
  planGoals?: { time: string; soc: number }[]; // Vehicle plan goals within the horizon (%), not capped at the limit
}

// Single profile summarized into the household demand time series
export interface DemandDetail {
  type: "home" | "heating" | "unmodelled"; // Origin of the profile
  title?: string; // Loadpoint title, unset for the base load
  values: number[]; // Energy per slot (Wh)
}

// Optimization details with timestamps and battery information
export interface OptimizationDetails {
  timestamp: string[]; // Array of ISO timestamp strings
  batteryDetails: BatteryDetail[]; // Array of battery detail objects
  demandDetails: DemandDetail[] | null; // Profiles summarized into the household demand, null when there is nothing to break down
}

// Error response
export interface Error {
  message: string; // Error description
}

// Tariff zone configuration
export interface Zone {
  price: number | null;
  days: string;
  months: string;
  hours: string;
}
