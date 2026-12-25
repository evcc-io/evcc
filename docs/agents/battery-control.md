# Battery Params and Battery Control

Purpose of the battery params in meter templates, who reads them, and which value belongs into which register when a template implements `batterymode`.

## Params

| Param | Purpose | Read by |
| ----- | ------- | ------- |
| `capacity` | Usable capacity (kWh) | optimizer, UI |
| `minsoc` | SoC at which the inverter stops discharging on its own. Determines the energy that is still available | optimizer, smart mode (battery counts as empty), `limitsoc` |
| `maxsoc` | SoC at which the inverter stops charging on its own. Determines the energy that can still be charged | optimizer, grid charging (stops at this SoC), `limitsoc` |
| `maxchargepower` | System limit in normal operation: most power the battery can charge with, from any source | optimizer (`CMax`), load management only if `gridchargepower` is not configured |
| `maxdischargepower` | System limit in normal operation: most power the battery can discharge with | optimizer (`DMax`), smart mode (battery share of vehicle charging) |
| `gridchargepower` | Power used for forced charging from grid. Optional, defaults to `maxchargepower` | load management (headroom before grid charging starts), optimizer (`CMaxImp`) |
| `gridchargeexempt` | Inverter limits its own grid import, load management does not hold back grid charging | load management |

`minsoc`, `maxsoc`, `maxchargepower` and `maxdischargepower` are getters first. They describe the system, the power limits are not setpoints for grid charging. Go interfaces: `api.BatteryPowerLimiter` (both values, or none if one is missing), `api.BatteryGridChargeLimiter`, `api.BatteryGridChargeExempt`.

If the device provides its SoC limits, an empty `minsoc` or `maxsoc` (0 or 100) is read from it on every cycle. If neither user nor device provide a value, `minsoc` is 0 and `maxsoc` is 100. Do not use the `fallback` plugin for this: it reads only once and rejects 0, but the reserve can change and 0 % is valid. Never read a register that the template writes via `limitsoc`, otherwise the last written limit becomes the new minimum.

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
- The same applies to `minsoc` and `maxsoc`: only write them if there is no other way, that is if holding or charging works by raising the discharge floor (e.g. `limitsoc`), or if a command requires a target SoC. Prefer blocking discharge by power or current. Writing it needlessly overwrites the limits set on the device, with 0 or 100 if the param is left empty
- Use `minsoc+set` and `maxsoc+set` only in templates that write the value
- Every mode has to work from every other mode. Do not rely on `normal` being applied in between
- `discharge` is forced discharge to grid. It is only used if the user enables grid discharge
- Without a separate setpoint register, `charge` writes `gridchargepower` to the charge limit (SolarEdge Hybrid). All other modes that allow charging must restore `maxchargepower`

### Grid charge power in `charge`

`gridchargepower` stays optional and falls back to `maxchargepower`, so existing configurations behave as before. It is not capped at `maxchargepower`. If `maxchargepower` is not configured but the device provides a rating, it is capped at the rating at runtime. Use the include from `battery-params.tpl` for the value to write:

```yaml
# in mode charge: value to write
value: {{ include "gridchargepower-setpoint" . }}
# next to battery-params or battery-power: configured value for load management and optimizer, empty means not configured
gridchargepower: {{ .gridchargepower }} # W
```

For devices providing a rating, write the setpoint via `fallback` with `limit`, and publish it with `battery-gridchargepower-rated`:

```yaml
- source: fallback
  value: {{ include "gridchargepower-setpoint" . }}
  limit: {{ include "gridchargepower-limit" . }} # true unless maxchargepower is configured, which overrides the rating
  fallback:
    source: modbus # rating
  set:
    source: modbus # setpoint
```

For SMA, pass `"gridcharge" true` to `sma-rated-setpoint`. Go implementations read `GridChargePower` and register `implement.BatteryGridChargeLimiter` (see `meter/rct.go`).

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
