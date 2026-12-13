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

The solar forecast and the base load profile are anchored to the current situation
using the last completed 15min metrics slot, decaying linearly over 4 slots:

- base load: the measured home consumption replaces the first slot and decays into the profile
- solar: the scale factor measured production/forecasted production is applied to the first slot and decays towards 1

### Solar nowcast

If forecast adjustment is enabled, the produced/forecasted solar ratio of the last hour (capped at 1, or at the long-term scale if that is higher) replaces the long-term scale for the next slots of today. It fades linearly back to the long-term scale over the following 2 hours. Replays against measured production showed a longer fade to predict worse than the long-term scale, as fog lifts and low sun or shading dips recover. This catches what forecast models miss, like snow on the modules or low stratus. It is skipped while the forecast in that hour is negligible (night), when pv metering data of the hour is incomplete, and during curtailment or while the hour still includes it. Curtailment means an active HEMS limit, or export of at least 95% of the configured grid export limit.

Once the forecast expects no more production for today, a day on which less than 10% of its forecast (at least 2 kWh) was produced is held. The ratio only counts if complete metering data covers at least half of the forecast recorded that day and there was no curtailment. A held day is handled as follows: the day ratio is stored, applies in full for 48 hours and then fades back to the long-term scale over another 24 hours. The 48 hours cover planning for tomorrow while today has not yet refreshed the hold. This covers snow on the modules, which stays through the night while day-ahead prices are planned against. The nowcast of the last hour still corrects the next slots on top of the held ratio, and a nowcast above 50% or a completed day of 10% or more ends the hold. Without a hold, tomorrow and later keep the long-term scale.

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
