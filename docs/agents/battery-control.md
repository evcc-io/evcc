# Battery Params and Battery Control

Purpose of the battery params in meter templates, who reads them, and which value belongs into which register when a template implements `batterymode`.

## Params

| Param | Purpose | Read by |
| ----- | ------- | ------- |
| `capacity` | Usable capacity (kWh) | optimizer, UI |
| `minsoc` | SoC at which the inverter stops discharging on its own. Determines the energy that is still available | optimizer, smart mode (battery counts as empty), `limitsoc` |
| `maxsoc` | SoC at which the inverter stops charging on its own. Determines the energy that can still be charged | optimizer, grid charging (stops at this SoC), `limitsoc` |
| `maxchargepower` | System limit in normal operation: most power the battery can charge with, from any source | optimizer (`CMax`), load management only if `gridchargepower` is not configured |
| `maxdischargepower` | System limit in normal operation: most power the battery can discharge with. Defaults to `maxacpower` and is capped at it | optimizer (`DMax`), smart mode (battery share of vehicle charging) |
| `maxacpower` | AC rating of the inverter, default and cap for `maxdischargepower`. Read from the device where possible | `maxdischargepower`, pv (excess DC) |
| `gridchargepower` | Power used for forced charging from grid. Optional, defaults to `maxchargepower` | load management (headroom before grid charging starts), optimizer (`CMaxImp`) |
| `gridchargeexempt` | Inverter limits its own grid import, load management does not hold back grid charging | load management |

`minsoc`, `maxsoc`, `maxchargepower` and `maxdischargepower` are getters first. They describe the system, the power limits are not setpoints for grid charging. Go interfaces: `api.BatteryPowerLimiter` (both values, 0 if unknown), `api.BatteryGridChargeLimiter`, `api.BatteryGridChargeExempt`.

If the device provides its SoC limits, declare them as `default` and render `{{ .minsoc:default }}` and `{{ .maxsoc:default }}`. If neither user nor device provide a value, `minsoc` is 0 and `maxsoc` is 100.

### Discharge limit and AC rating

Charge and discharge limit are independent. If only one is known it is used, and never as replacement for the other one.

The battery discharges through the inverter, so it cannot supply more than `maxacpower`. The published discharge limit is `maxdischargepower`, capped at `maxacpower`, or `maxacpower` if `maxdischargepower` is unknown. Both are configured or read from the device.

- Render `maxacpower` for `pv` and `battery` (`{{- if ne .usage "grid" }}`)
- Restrict it to `usages: ["pv"]` if the value does not limit the battery: sum of several inverters (SMA Data Manager) or rated solar power (Atmoce)
- Prefer a device value over a template default. Suitable are ratings and configured output limits. Unsuitable are limit registers that `batterymode` itself writes (Marstek Venus 44002/44003) and registers with the momentarily available power (Anker Solarbank Max AC 10036/10038), as ratings are read only once
- An inverter rating of a hybrid system is `maxacpower`, not `maxchargepower`, as solar power may charge the battery on the DC side (OpenEMS `EssMaxApparentPower`)
- Undocumented or firmware dependent settings are only offered as `service` without `fallback` and not read at runtime, as a failing read hides both limits (Solinteg 50020/50021)
- Only the published value is affected. Values written to the device are not capped, as the register may limit the DC side (SolarEdge Hybrid)

## Writing the values to the device

Some devices need the limits written back, because a mode changes a limit register that the next mode has to restore. `holddischarge` sets the discharge limit to 0, `holdcharge` the charge limit.

| Mode | Charge limit register | Discharge limit register | Forced power setpoint |
| ---- | --------------------- | ------------------------ | --------------------- |
| `normal` (1) | restore `maxchargepower` | restore `maxdischargepower` | clear |
| `holddischarge` (2) | restore `maxchargepower` | 0 | clear |
| `charge` (3) | `gridchargepower` | device specific | `gridchargepower` |
| `holdcharge` (4) | 0 | restore `maxdischargepower` | clear |
| `discharge` (5) | device specific | restore `maxdischargepower` | `maxdischargepower` |

- Only restore a limit that another mode changes. A device that leaves its limits alone needs neither value written
- Every mode has to work from every other mode. Do not rely on `normal` being applied in between
- `discharge` is forced discharge to grid. It is only used if the user enables grid discharge
- `limitsoc` writes `minsoc` in `normal`. Never read `minsoc` from the register that `limitsoc` writes, otherwise the last written limit becomes the new minimum. If neither user nor device provide a value, `limitsoc` writes 0 for `minsoc` and 100 for `maxsoc`
- Without a separate setpoint register, `charge` writes `gridchargepower` to the charge limit (SolarEdge Hybrid). All other modes that allow charging must restore `maxchargepower`

### Grid charge power in `charge`

`gridchargepower` stays optional and falls back to `maxchargepower`, so existing configurations behave as before. Use the include from `battery-params.tpl` for the value to write:

```yaml
# in mode charge: value to write
value: {{ include "gridchargepower-setpoint" . }}
# next to battery-params or battery-power: configured value for load management and optimizer, empty means not configured
gridchargepower: {{ .gridchargepower }} # W
```

If `maxchargepower` has a device default, use `gridchargepower-source` instead. It returns a plugin config:

```yaml
- source: write
  get: {{ include "gridchargepower-source" . }}
```

For SMA, pass it as `get` to `sma-rated-setpoint`. Go implementations read `GridChargePower` and register `implement.BatteryGridChargeLimiter` (see `meter/rct.go`).

Check what the register limits:

- **Grid import only** (GoodWe `EMSPowerSet`): matches the optimizer model, solar power is charged on top
- **Minimum and maximum registers** (SMA Hybrid, SMA SBS, Sofar G3): write `gridchargepower` to both. Writing `maxchargepower` as maximum could allow more solar charging, but it is unverified whether these devices fill the range from grid
- **Total battery power** (SolarEdge `StorageRemoteCtrl_ChargeLimit`): solar power counts towards the limit as well, so with surplus the battery charges slower than planned

## Shared help texts (`+set`)

The help text has to tell the user when evcc writes a value to the device. Templates reference a variant of the param by name suffix, defined in `util/templates/defaults.yaml` with only the differing properties:

```yaml
params:
  - preset: battery-params
  - name: gridchargepower+set
```

The suffix is resolved when the template is loaded. `render`, user configuration and UI only see `gridchargepower`. Precedence: template, override (`+set`), preset, base param. An override cannot reset a property to its zero value (`advanced: false`, empty default), the base value wins.

Use the variant only if the template or its Go implementation writes the value. This includes `maxchargepower` if it is only written as fallback for `gridchargepower`.
