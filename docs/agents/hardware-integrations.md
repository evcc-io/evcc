# Hardware Integrations: Chargers, Meters, Vehicles

## Integration Pattern

All device types use a registry-based factory pattern:

```go
// Self-registration in init()
func init() {
    registry.AddCtx("typename", NewFromConfig)
}

func NewFromConfig(ctx context.Context, other map[string]interface{}) (api.Charger, error) {
    // Parse config, create client, return implementation
}
```

Optional interfaces are added via the decorator pattern:
```go
//go:generate decorate -f decorateXxx -b *Xxx -t "api.PhaseSwitcher,Phases1p3p,func(int) error"
```

## Charger Implementations

### By Protocol

| Protocol | Examples |
|----------|---------|
| HTTP/REST | Easee (REST+SignalR), Wallbox, go-e, OpenWB, Shelly |
| Modbus RTU/TCP | KEBA, Wallbe, CFOS, Bender, Delta, Mennekes |
| OCPP 1.6 | Generic charge point server |
| EEBus/ISO 15118 | EEBus SPINE protocol |
| UDP/Custom | KEBA UDP, OpenEVSE, Wattpilot, NRGKick |
| MQTT | OpenWB, Tasmota, Shelly |
| Smart Socket | Shelly, Tapo, TP-Link, FritzDECT |

### Required Charger Interface

```go
type Charger interface {
    ChargeState
    Enabled() (bool, error)
    Enable(enable bool) error
    CurrentController
}
```

Where `ChargeState` provides `Status() (ChargeStatus, error)` (A/B/C) and
`CurrentController` provides `MaxCurrent(current int64) error`.

### Optional Charger Interfaces

- `ChargerEx` — `MaxCurrentMillis(float64)` for milliamp precision
- `PhaseSwitcher` — `Phases1p3p(int)` to switch 1p/3p
- `Meter` / `MeterEnergy` — built-in power/energy measurement
- `PhaseCurrents` / `PhaseVoltages` — per-phase readings
- `ChargeRater` — `ChargedEnergy()` for session energy
- `ChargeTimer` — `ChargeDuration()` for session time
- `Identifier` — `Identify()` for RFID/vehicle identification

### Session and Energy Semantics

Implement `MeterEnergy`, `ChargeRater`, `ChargeTimer` or `ConnectionTimer` only if the device matches these semantics.

**Session and transaction**

- A session lasts from vehicle connect to disconnect and comprises at most one transaction
- The charger starts the transaction on authorization (RFID, app) or on connect by autostart (free charging, Plug & Charge). Both may coincide with connect
- evcc does not start transactions. The only exception is OCPP `RemoteStartTransaction` with the `remotestart` option, as workaround for broken firmware

**`MeterEnergy`** (`TotalEnergy()`)

- Lifetime register of the device, increasing monotonically
- Never reset per session, OCPP transaction or charge cycle
- For a charge meter the loadpoint derives the session energy and the session's meter start and stop readings from its differences

**`ChargeRater`** (`ChargedEnergy()`) and **`ChargeTimer`** (`ChargeDuration()`)

- Reset to zero by the charger at transaction start, not with the first charging period
- Keep counting across charging pauses: energy keeps its value, duration sums charging periods only
- Must not reset within the session and must still be readable at disconnect
- Between connect and transaction start the values are undefined. The loadpoint ignores each value until it drops below the one read at connect (charger reset) or charging starts. A charger that never resets is counted from the value read at connect
- A transaction already charging when the connect is detected counts from zero
- At startup the current value is taken as offset

**`ConnectionTimer`** (`ConnectionDuration()`)

- Time since vehicle connect, i.e. since session start, including pauses and the time before transaction start
- Alternatively the value may stay at zero from connect until transaction start and count from transaction start until disconnect, including pauses. A disconnect and reconnect between two polls before transaction start then goes undetected, since the value does not drop
- Reset to zero by the charger on connect, never within the session. A value that keeps the previous session's count until transaction start is not allowed: its drop at transaction start would be detected as reconnect
- Not displayed: the loadpoint measures the connected duration itself. It only uses this value to detect a disconnect and reconnect between two polls: a drop while connected starts a new session
- Only read while connected, the value after disconnect does not matter
- May be derived, e.g. from a session identifier, as long as a new session drops the value (Zaptec)

**Loadpoint fallbacks**

- `ChargeRater` is only used without a separate charge meter, otherwise the session energy comes from the charge meter's `TotalEnergy()`
- A charge meter without `MeterEnergy` is supported: the loadpoint integrates its charge power over time instead. Do not expose a register that does not match the `MeterEnergy` semantics just for session accounting
- Without `ChargeTimer` the loadpoint measures the time from charger enable or charging start

### Key Implementations

- **Easee** — REST + async SignalR; see `docs/agents/easee-architecture.md` for full detail
- **OCPP** (`charger/ocpp.go`) — Full 1.6 with charge point management
- **go-e** — Dual API (v1 local HTTP, v2 cloud); phase switching on v2
- **EEBus** — Complex SPINE protocol with USE cases (CEM, EV, EVCC). evcc also serves the grid meter as MGCP Grid Connection Point (`server/eebus/gcp.go`), only if the meter has both energy directions and is not itself an EEBus meter
- **Generic configurable** (`charger/charger.go`) — plugin-driven via YAML template

### Adding a New Charger

1. Create `charger/xxx.go` (or YAML template in `templates/definition/charger/`)
2. Implement `NewXxxFromConfig()` returning `api.Charger`
3. Required: `Status()`, `Enabled()`, `Enable()`, `MaxCurrent()`
4. Register: `registry.AddCtx("xxx", factory)` in `init()`
5. Optional: add decorator for PhaseSwitcher, Meter, etc.
6. Add template: `templates/definition/charger/xxx.yaml` for UI metadata

## Meter Implementations

### By Category

| Category | Examples |
|----------|---------|
| Modbus/SunSpec | SDM630, SMA, Fronius, Victron |
| HTTP/REST | Homewizard, Shelly Gen3, E3DC |
| Smart Home | HomeAssistant entities, Homematic |
| Battery/Storage | Tesla Powerwall, LG ESS, Zendure |

### Required Meter Interface

```go
type Meter interface {
    CurrentPower() (float64, error)  // watts
}
```

### Optional: `MeterEnergy`, `PhaseCurrents/Voltages/Powers`, `Battery`, `BatteryCapacity`

### Key Implementations
- **mbmd** (`meter/mbmd.go`) — RS485 device library with auto-detection
- **SunSpec** (`plugin/sunspec.go`) — Modbus model-based point queries
- **Generic** — plugin-driven (HTTP, Modbus, MQTT sources)

## Vehicle Integrations

| Manufacturer | API Type |
|-------------|----------|
| Tesla | Fleet API + vehicle-command proxy |
| VW Group | WeConnect (VW, Audi, Skoda, Seat, Cupra) |
| Hyundai/Kia | BlueLink (regional variants) |
| BMW/Mini | ConnectedDrive v2 |
| Mercedes | Official API |
| Renault/Nissan | Renault API + Carwings |
| Ford | FordConnect (US/EU) |
| Porsche | Porsche Connect |
| PSA Group | Peugeot, Citroen, DS, Opel |
| Generic | OVMS, Tronity |

### Required Vehicle Interface

```go
type Vehicle interface {
    Battery          // Soc() (float64, error)
    BatteryCapacity  // Capacity() float64
    IconDescriber    // Icon() string
    FeatureDescriber // Features() []Feature
    PhaseDescriber   // Phases() int
    TitleDescriber   // GetTitle() string
    SetTitle(string)
    Identifiers() []string
    OnIdentified() ActionConfig
}
```

### Optional: `SocLimiter`, `ChargeState`, `VehicleRange`, `VehicleOdometer`, `VehicleClimater`, `VehiclePosition`, `CurrentLimiter`, `CurrentController`, `ChargeController`, `Resurrector`

### Polling Strategy

Configurable: always / while charging / while connected. Interval-based caching
to avoid excessive cloud API calls. OAuth2 token handling built into each provider.

MG/SAIC wake-up runs a bounded status refresh, charging-data fetch and start-charge
sequence in the background. Deferred requests retain their event ID, including
after session renewal. HTTP 200 and outer code 0 are not vehicle acknowledgements:
start requires `chrgCtrlResp=1` and `rvcReqSts=2`. Further attempts use the existing
loadpoint wake-up timer, not a separate MG start retry loop.
Rejected starts are logged at DEBUG; exhausted retries use the existing
vehicle-asleep notification. Other wake-up errors remain at ERROR.

## Auto-Detection (`cmd/detect/`)

Task-based parallel IP scanning:
`ping` -> `tcp_http` -> `tcp_modbus` -> `sunspec` -> device-specific probes

Detects: OpenWB, SMA, KEBA, E3DC, Sonnen, Tesla Powerwall, Wallbe, Fronius,
Tasmota, Shelly, Phoenix, and many more.
