# Optimizer

Optimizer uses mixed integer linear programming (MILP) to minize a cost function. The optimizer model implementation honors:

- energy consumption/ feed-in costs
- solar forecast
- base load (aka home) energy demand
- end of forecast commercial value
- strategy- either "charge before export" (charge loads as soon as possible) or attenuating grid peaks on the demand side, the feed-in side or both
- home battery or loadpoint/vehicle...
  - capacity, soc and charge goals
  - charge/discharge power limits and efficiency

Optimization spans N slots with N being minimum of available forecast data.

## Parameters

### Energy consumption/ feed-in costs/ Solar forecast

Grid/ feed-in/ solar tariff data.

TODO

- [ ] make feed-in optional
- [ ] make solar optional

### Base load energy demand

Collected 15min energy profile over the last 4 weeks, averaged per slot. A per-slot percentile (e.g. 50 = median, robust against a few heavy days) can be configured via `/api/profilepercentile` instead.

Days are classified against the household's own base load, the median of the night hours 0-6 over the last 8 weeks so that a long vacation does not lower it:

- absent: daily energy below 1.35 × 24h base load and no hour above 2.5 × base load (vacation)
- outlier: daily energy above 2 × the median day

Absent and outlier days are excluded from the 4 week profile without replacement, so seasons are not mixed. Incomplete days are kept. Nothing is excluded when fewer than 7 days would remain.

### Forecast uncertainty

By default the optimizer plans on the forecasts as they are. A risk profile makes it hedge against forecast errors: `POST /api/optimizerriskprofile` with `{"solar": 0.3, "demand": 0.2, "budget": 8}` assumes that a slot may deliver 30% less solar and need 20% more energy than forecasted, in at most 8 slots per day. `DELETE /api/optimizerriskprofile` removes it.

### Measured value blending

The base load profile is anchored to the current situation using the last completed 15min metrics slot:
the measured home consumption replaces the first slot and decays linearly into the profile over 4 slots.

### Solar forecast adjustment

If forecast adjustment is enabled, the solar forecast is multiplied by the long-term scale, the median produced/forecasted ratio of the last 30 days.
The published solar forecast (`forecast.solar` and the daily energies) carries the same adjusted values as the optimizer input. Toggling the adjustment republishes it right away.

### Solar nowcast

With forecast adjustment enabled, the produced/forecasted solar ratio of the last hour replaces the long-term scale for the next slots of today. It fades linearly back to the long-term scale over the following 2 hours, counted from the start of the current slot so the published forecast changes once per slot. Replays against measured production showed a longer fade to predict worse than the long-term scale, as fog lifts and low sun or shading dips recover. This catches what forecast models miss, like snow on the modules or low stratus. The ratio is capped at the long-term scale, so the nowcast only ever lowers the forecast: a forecast that is too low in general is up to the long-term scale. It is skipped while the forecast in that hour is negligible (night), when pv metering data of the hour is missing, and during curtailment or while the hour still includes it. A failed meter read is stored as zero production, so a pv meter that cannot be reached lowers the nowcast. Curtailment means an active HEMS limit, or export of at least 95% of the configured grid export limit.

### End of forecast commercial value

Use minimum of energy consumption cost.

### Home Battery

### Loadpoint and Vehicles

- home battery or loadpoint/vehicle...
  - capacity, soc and charge goals
  - charge/discharge power limits and efficiency

Without vehicle capacity or soc a configured session energy limit is modelled instead:
state is the session's charged energy, goal is the limit. Loadpoints with neither are
not modelled at all- their power is added to the base load.
