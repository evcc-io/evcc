# Plugin System

The plugin system (`plugin/`) provides protocol-level abstraction for device
communication. Plugins implement typed getter/setter interfaces and are composed
into charger, meter, or vehicle implementations via configuration.

## Plugin Types

| Plugin | Protocol | Key Config |
|--------|----------|------------|
| `http` | HTTP/REST | `uri`, `method`, `headers`, `auth`, `cache`, `timeout` |
| `mqtt` | MQTT | `topic`, `retained`, `payload` template, `timeout` |
| `modbus` | Modbus TCP/RTU | `uri`, `register`, `scale`, `baudrate`, `rtu` |
| `sunspec` | SunSpec/Modbus | Model-based point queries via device tree |
| `js` | JavaScript/WASM | Inline script evaluation |
| `go` | Go runtime | Dynamic Go code |
| `gpio` | Linux GPIO | Digital I/O for relays |

## Getter/Setter Interfaces

```go
type StringGetter func() (string, error)
type FloatGetter  func() (float64, error)
type IntGetter    func() (int64, error)
type BoolGetter   func() (bool, error)
// + corresponding Setter types
```

## Pipeline Transforms

Plugins support chained transforms: `scale`, `offset`, `lookup`, `regex`.

HTTP setters run the response through the configured pipeline and propagate
errors. To reject unsuccessful JSON acknowledgements, use a `jq` expression such
as `if type == "object" and .result == true then . else error("write rejected") end`.
Returning `false` alone does not fail a write. A configured JSON transform also
rejects empty or non-JSON responses; setters without transforms still accept them.

## Template-Based Device Configuration

Devices can be defined entirely via YAML templates using plugins:

```yaml
# templates/definition/charger/example.yaml
status:
  source: http
  uri: http://{{ .host }}/status
enable:
  source: http
  uri: http://{{ .host }}/enable
  method: POST
maxcurrent:
  source: http
  uri: http://{{ .host }}/current/{{ .maxcurrent }}
```

The generic configurable charger (`charger/charger.go`) wires these plugin
configs into the `api.Charger` interface at runtime.

Templates render once at config time. HTTP `uri` and `body` are templates
themselves, evaluated per request (`util.ReplaceFormatted`: sprig, `addDate`,
`timeRound`). Defer `now` to request time with a raw string:
`` {{ `{{ now | date "2006-01-02" }}` }} ``.

### Curtailment

`meter/measurement/curtailer.go` exposes `api.Curtailer` (percent of nominal power).
Devices that take a percentage use `curtailpercent` (setter) and `curtailedpercent` (getter), the
setter value is available to scripts and templates as `curtail`.
Devices that take a power limit use `curtailpower` (setter, W) and `curtailedpower`
(getter, W) instead of converting in the template. The reference is `nominalpower`
(number or getter, W), which templates have to pass explicitly.

- `curtail` (bool setter) is optional and switches the limit: below 100 % the limit is written
  first, then enabled. At 100 % it is disabled, `curtailpercent` still writes 100 before that,
  `curtailpower` is not written. Devices that need another order use a `sequence` in the limit
  setter instead
- `curtailpower` is written below 100 %. Without `curtail`, 100 % writes the nominal power,
  or calls `curtailpercent` if configured as well (e.g. to write a "no limit" value)
- `curtailedpower` returns a negative value while the device limit is off, any value
  at or above the nominal power also reads as 100 %
- `curtailed` (bool getter) is optional: while false the state is 100 % without reading the limit
- Without `nominalpower` the device fails to start.
  It is read on use, use the `default` plugin to keep a rating read from the device
- If the rating cannot be read, partial curtailment falls back to 0 W (curtailing more than
  requested is compliant), 0 % and releasing need no rating. Without `curtail` or `curtailpercent`
  the limit could not be released again, so nothing is written and the request is retried

## Param Suggestions and Discovery

Template params get suggestions from services (`service:`), see the `service`
and `discovery` sections in `templates/README.md` for the contract. Handlers
register in `init()` via `service.Register` (`server/service/registry.go`),
object responses use `service.Option` (`util/service/helper.go`) and render as
`Helper/Combobox.vue`.

For values the device can report itself (nameplate ratings, power limits),
keep the param optional and declare the read once as plugin config in the
param's `default`. `render` uses it as `{{ .<param>:default }}`, the UI shows
the device value below the field, see `default` from device in
`templates/README.md`. Speedwire params use `source: sma` with `uri: "{{ .host }}"`,
their `render` keeps the plain value as `type: sma` reads the device itself.

`default` returns `value` if set and non-zero, otherwise reads the
`default` source once (failures and zero readings retry). A real 0 can't be configured.
It has no `scale`: `value` and the reading must both be in the native unit (W, kWh),
so scale the reading in the `default` source:

```yaml
maxchargepower:
  source: default
  value: {{ .maxchargepower }} # W
  default:
    source: modbus # device maximum
    scale: 100 # 0.1 kW to W
```

`write` is a setter that writes the value read from `get` to `set` and ignores
the value passed in, e.g. to write a limit when switching the battery mode.
The write fails without writing if `get` fails, e.g. no `value` and the `default`
source can't be read. `scale` of the `set` source converts the native unit to
the register unit. For a fixed value use `const` with `set` instead:

```yaml
- source: write
  get: {{ .maxchargepower:default }} # W
  set:
    source: modbus # limit register
    scale: 0.1 # W to 0.01 kW
```

`get` is read with the type of the setter, integer setters get a rounded value.

Local network discovery lives in `util/discovery` (mDNS, SSDP, neighbor table,
reverse DNS; no raw sockets, no port scans) and feeds `network/hosts`,
`network/report` and `network/scan` in `util/service/network*.go`. The vendor
list is generated from the IEEE registry (`make oui-update`), see
[Discovery Hints](discovery-hints.md) for the update routine.

- Scan: 3 s first pass (first request waits), 5 s second pass, repeated when
  older than a minute, results combined, hosts dropped after 30 minutes.
- mDNS: browses the types of the template hints plus all types announced in
  the network (DNS-SD enumeration), so reports show vendor types without a hint.
- A host keeps all its names (router name first, then mDNS), hostname hints
  match any of them.
- `EVCC_DISCOVERY_HOSTS` (JSON list of `discovery.Host`) replaces the scan,
  used in tests and for environments without network access. On macOS the neighbor table is empty for binaries started with
  `go run`, test with a built binary.

## Key Files

- `plugin/config.go` — plugin registry and config types
- `plugin/http.go` — HTTP plugin
- `plugin/mqtt.go` — MQTT plugin
- `plugin/modbus.go` — Modbus plugin
- `plugin/sunspec.go` — SunSpec plugin
- `charger/charger.go` — generic configurable charger using plugins
