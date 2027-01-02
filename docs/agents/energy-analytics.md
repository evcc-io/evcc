# Energy Analytics

How the Energy page turns 15-minute meter slots into attribution, cost, CO2, autarky and forecast accuracy. This is the conceptual model and the reasoning behind it. The code in `core/metrics/` and `assets/js/views/Energy.vue` is the reference for details.

## Data model

Everything derives from two tables written every 15 minutes:

- **Meter slots**: per entity `energy` and `returnEnergy` in kWh, optionally SoC or temperature. Entities belong to a group: `pv`, `grid`, `battery`, `home`, `loadpoint`, `consumer`, `meter`, `forecast`, `temperature`.
- **Tariff slots**: grid price, feed-in price, CO2 intensity and outside temperature at the same slot boundaries. Each value is optional, a slot exists as soon as one is known.

Directions per group:

| group     | energy      | returnEnergy |
| --------- | ----------- | ------------ |
| grid      | import      | export       |
| battery   | charge      | discharge    |
| pv        | production  | unused       |
| home      | consumption | unused       |
| loadpoint | charged     | unused       |
| consumer  | consumed    | unused       |
| meter     | metered     | reverse      |

`home` is not a meter. It is the residual of the live power balance: grid + pv + battery discharge minus loadpoint charging, clamped at zero, integrated per slot. It is the whole house load excluding loadpoints. Consumers are sub-meters of home; `meter` entities are monitoring only and never enter any balance.

Everything works on slots, never on session records. Sessions use an instantaneous solar share, the slot model only knows the sums of 15 minutes. The two will disagree on "solar %", by design. The Energy page follows the slot model, Sessions stay as they are.

## Source attribution

Each slot has sources (PV production, battery discharge, grid import) and sinks (home, battery charge, loadpoints, export). Which source fed which sink is not measurable, so it is assigned by a priority rule, applied per slot and summed over the period:

1. Sources in order PV, battery, grid.
2. Sinks in order export, home, battery charge, loadpoints.
3. Walk sources outer, sinks inner, moving `min(remaining source, remaining sink)` each step. Battery does not feed itself, grid does not feed export.

Export comes first because only own energy can be exported. A slot with both import and export keeps both: the export came from PV or battery, the import went to home, battery charge or loadpoints. Serving home first would hand it the exported PV and drop the import. Home, battery charge and loadpoints follow the rule the live control loop uses for the green share, so the page and the running system tell the same story. Home comes before loadpoints because the house load is not steerable while charging is. Anything a slot's sources cannot cover (meter mismatch, coarse counters, missing entity) is silently dropped rather than invented. Attributed totals are therefore always at or below the metered totals.

Everything downstream is built on these flows: the flow chart, the source mix bars (share of PV, battery, grid in what reached a sink), autarky, cost and CO2.

The flow chart shows the loadpoint sink as two sinks, charging and heating. Within a slot all loadpoints share the sink's source split, so the flows of the chargers and of the heaters each add up to their part of the sink and match the charging and heating cards.

The overview bar chart splits the metered production of each bucket (slot, day or month) with the attributed flows of that bucket, which the flow endpoint returns per bucket of its `aggregate`: export and battery charge are what production sent there, the remainder is direct use. Battery energy charged from the grid is therefore no battery charge of the production, and a month shows the sum of its days. Never split bucket sums on the client: a bucket that both charged from the grid and produced would hand the grid charge to the production. Stacked from the baseline: direct use, battery charge, export above it, battery discharge and grid import below.

The usage view keeps that column, from minus import and discharge up to production, and fills it with sinks instead, each with all it received from production and import alike. The baseline just cuts through the stack, every sink stays one contiguous band. Bottom up: consumption, loadpoints, batteries, consumption again, export. Consumption is two series with one shared entity index (`paletteIndex`), only one carries a slot's value: the lower one when consumption alone covers the slot's withdrawal (it then spans the baseline and the other sinks sit on top), the upper one otherwise. This keeps the house load next to the baseline in pure production and pure withdrawal slots without reordering per slot; in mixed slots where a loadpoint crosses the baseline, consumption sits above it. Tooltip and legend merge the two series into one entry. Energy no sink explains stays with consumption, a sink no source covers is not drawn.

## Metered versus attributed

Headline numbers that a user can compare against their meter (grid import, grid export, production, home consumption, battery charge and discharge) are metered sums. Numbers that describe relationships (autarky, self-consumption, source mix, savings) are derived from the attribution. The two can differ, which is accepted: counters that tick in 0.1 kWh steps land a slot late and lose several percent to the attribution. A cost box never claims to explain more energy than the tariff-covered attributed energy.

The flow chart follows the same split. Its node labels are the metered totals of the cards, its links are attributed and add up to less.

## Derived ratios

- **Autarky** = 1 - attributed grid import over what reached home and loadpoints. Grid energy charged into the battery counts as import, so it can be lower than the grid share of the summary ring suggests.
- **Self-consumption** = 1 - export share of PV production.
- **Source mix per sink** = share of each source in the energy that reached that sink.

All ratios are clamped to 0 to 100 percent and fall back to zero when the denominator is zero.

## Cost and CO2

Prices are applied at slot level and summed, never as period average times energy. A day of cheap solar noon plus expensive evening import must not be priced at the daily mean.

Per slot with a grid price:

- Import cost = import × grid price. Export revenue = export × feed-in price.
- **Consumption cost**: grid energy that reached home or loadpoints at the grid price, plus PV energy that reached them at the feed-in price. The feed-in price is the opportunity cost: that kWh could have been sold. Battery energy is priced at what it cost to charge, see below.
- Each flow into home or loadpoints carries its own cost and priced energy under the same rule. Consumption cost is the sum of these flows, and it can be split by source.
- **Baseline**: the same consumed energy at the period's average grid price, as if there were no PV and no battery. The page derives it from the average grid price and the priced consumption.
- **Savings** = baseline - consumption cost. The baseline is a household that uses the same energy spread evenly over the period, all from the grid. Consuming when the grid is cheaper or cleaner than average therefore counts as savings, load shifting is meant to show up here.

CO2 works the same way with grid intensity, but self-produced energy counts as zero, so consumption CO2 is only the grid share, including the grid energy the battery carries.

The battery carries a stock of energy with its cost. Charging adds the attributed energy at the price of its source: grid at the grid price, PV at the feed-in price. Discharging takes energy out at the stock's average price, so a battery charged from the grid at night costs the night price when it is discharged at noon. A discharge the stock cannot cover is priced as own energy at the feed-in price, which is also the start of the history. An efficiency models the losses: charged energy keeps its full cost and CO2 but only that share enters the stock, so a kWh out costs more than a kWh in. It is the round trip efficiency metered over the 60 days before a day: a fit of the SoC change of 6 h windows to their charged and discharged energy (`roundTrip`), which needs no capacity and also holds for windows that do both. Several batteries count by their charged energy. Without 10 days of such windows, or with a result below 50%, a battery counts with `batteryEfficiency`, 0.9. That is also the limit: a higher value means a battery metered on the DC side, without the inverter losses, or counters that are off. Discharges of a better battery outrun the stock and end up in the own energy fallback. The optimizer gets the same value per battery, split evenly into charging and discharging. The site publishes it per battery as `efficiency` in `battery.devices`, read from the database once a day. The SoC bounds the stock from above: at the start of each slot it is scaled down to the SoC times the energy a battery delivers per SoC percent, 1/b of the same fit, summed over the batteries (`ceiling`). The newest 40 windows, about 10 days, are fitted as well and the larger value counts, because the 60 day fit stays too low for weeks after a capacity upgrade. Scaling keeps the price, CO2 and PV share per kWh, so an efficiency that is too high cannot pile up energy beyond what the battery holds, and a full battery resets the error. There is no ceiling while a battery with windows in the 60 days lacks a fit, a fit above 100% round trip or a SoC in the slot. The stock is never raised to the SoC, a deficit stays in the own energy fallback. The stock carries CO2 the same way: grid energy at the grid intensity, PV at zero. It also carries the PV share: energy charged from PV counts as PV, a discharge passes the stock's share on and what the stock cannot cover is own energy, so PV as well. Home and loadpoint flows report it as `pvEnergy`, directly from PV or via the battery, the base for self-consumption including stored PV energy. Energy charged in a slot without a price or CO2 value counts as unknown and does not dilute the average. A discharge is taken out of the stock in full, also the part that goes to export.

`metrics.BatteryValue` gives the average price and CO2 per kWh of the stock at the start of the current slot. The rollup worker computes it once per slot and after a change to the history, so the control loop never reads the database for it. The site publishes them as `battery.price` and `battery.co2` (also to MQTT), absent while the stock holds no priced energy or none with a CO2 value.

The stock runs from slot to slot across day boundaries, so a day's rollup stores the stock at its end and the next day starts from it. A change to a completed day therefore drops the rollup of every later day (`writeDays`), the rolled up days stay a prefix of the history. A read that starts inside the rolled up history takes the stock from the last rolled up day before it (`stockAt`).

Slots without a price (or CO2 value) are excluded from the cost model on both sides. Every cost is therefore reported together with the energy it covers. The displayed "priced energy" is what the savings figure covers, so a partially priced period is visibly smaller instead of wrong. An average price is always cost divided by priced energy, never by all energy: the month in which price recording began would otherwise show a price that is far too low. The effective price per kWh shown next to savings is consumption cost divided by priced consumption, compared with the average grid price.

The grid history carries the same pair per bucket: import cost and feed-in revenue with their priced energy. The grid chart uses them for the amount and the effective price of a day or month.

Per-entity cost follows the same slot rule. A consumer inherits home's source split of each slot it ran in, a loadpoint the split of the loadpoint sink in that slot, scaled to the entity's energy of the slot and priced at that slot's tariff. Summed over the period this gives every consumer and loadpoint its own flows (`entities` in the flow response), so a dryer that ran at night on battery and grid shows exactly that, not the house's daily mix. "Others" is the per-slot residual of home minus the tracked consumers, clamped at zero, attributed the same way. The split is taken against the metered sink, so the part of a slot its sources could not cover stays out of the entity's flows as it does for the sink. Meters sharing a title form one entity, as in the history. The displayed energy of an entity stays the metered sum; the breakdown applies the entity's shares to it, and its price is cost over priced energy.

## Forecast accuracy

The PV forecast is persisted per slot alongside the meters. That is the latest forecast, made while the slot ran. The entire raw solar forecast is kept in the `forecasts` table whenever it changes, keyed like `meters` by the forecast entity and the slot it was taken in, in the `[[ts, W], ...]` notation of the websocket. A slot holds the first forecast seen in it, a later change within the slot is stored with the next slot. The earliest forecast for a slot is the oldest snapshot taken before it. Accuracy for a finished period:

- Per bucket (slot, day or month depending on the view), error = |forecast - produced|.
- Accuracy = Σ min(forecast, produced) / Σ max(forecast, produced), summed over the buckets that have a forecast. Computed as (total - Σ error) / (total + Σ error) with total = Σ forecast + Σ produced.

Accuracy is the area both curves share divided by the area covered by either one (weighted Jaccard similarity, intersection over union). The figure is meant for casual users, so it maps to what the chart shows and always stays within 0 to 100%: 100% for identical curves, 0% when they never overlap. Too much and too little production weigh the same, a forecast at half or at double the produced level gives 50%. Comparing per bucket keeps an over-forecast morning and an under-forecast afternoon from cancelling out. The total delta (forecast minus produced) is shown separately as "x kWh above/below" so the user sees both the shape error and the level bias. In the chart the same data is drawn as floating segments from the forecast value to the produced value.

For the running day the accuracy is not yet meaningful, so the tile shows the remaining expected production instead.

Buckets that have no persisted forecast slot (restart gaps, forecast provider outage) are skipped entirely: they carry no error, no anchor and are not drawn. Showing a full-height bar for "forecast unknown, production known" would read as a giant miss.

The forecast source changed over time in real installations. Comparing accuracy across periods with different providers is not supported, and there is no "valid since" marker for forecast quality.

## Missing, partial and implausible data

Principles:

- **Hide, do not fake.** A card whose group has no metered energy in the period is not rendered. The page's empty state keys on any metered energy, not on attribution, so a PV-only or battery-only setup still gets a page.
- **Show what is covered.** Cost and CO2 tiles print the priced energy they explain. Without any tariff data they show a "no price data" state with a link to tariff configuration instead of zeros.
- **Drop, do not stretch.** Attribution never scales a source up to meet a sink. Unexplained energy disappears from ratios rather than being assigned to grid by default.
- **Clamp residuals at zero.** "Others" (home minus tracked consumers) is clamped per slot so meter noise or a consumer briefly exceeding home never produces negative consumption.
- **A single missing slot is interpolated once, at write time.** A slot missing between two measured slots (a restart) is persisted as the mean of its neighbors (`core/metrics/fill.go`), readers never interpolate energy. Gaps in existing history are filled once at boot, tracked by the `metricsFillVersion` setting, so a changed algorithm can regenerate the interpolated slots. Longer gaps stay empty, sums tolerate them. Recovered slots (downtime energy written into one slot) are kept in sums but excluded from profile averages, where they would distort the shape, and from the grid import peak, where they would read as a false peak.

Known data quality traits that are accepted, not fixed:

- Chargers that report energy hourly (Easee) lump an hour into one slot. Daily sums are right, slot-level solar share and cost for those loadpoints are approximate.
- Battery counters with coarse resolution can show cumulative discharge above charge. An efficiency fitted from them is limited to its plausible range. Throughput and SoC are fine.
- Entities have different "valid since" dates. Autarky without a grid meter, or savings before tariffs were persisted, is simply absent or covers less energy.

## Daily rollup

Reading every slot of a month or year is too slow on small devices, so completed local days are summed up once and stored (`core/metrics/daily.go`).

- `meters_daily` holds the energy and grid cost sums per entity and day. `meters_flows_daily` holds the attribution of the day as JSON. A day is rolled up if and only if it has a row in `meters_flows_daily`, also without data. There is no other state, the rolled up days may have gaps.
- Day and month aggregates and the flows read the rolled up days that are inside the period from start to end from these tables. Everything else comes from the slots: the current day, partial days at the edges of a period, days that are not rolled up, 15 minute and hourly aggregates. A reader gets the days and their rows in one statement, so it never sees half a day.
- A day is rolled up once its slots cannot change anymore (`dailyDelay`). One background worker (`metrics.Rollup`, started by the run command) rolls up the days that are missing between the first slot and the last completed day: at startup, when the next day completes and after a change to completed days. A read never rolls up. A failed rollup is logged and retried after 15 minutes. Other commands (`evcc dump`, `evcc metrics`) read the rollup but do not write it.
- Attribution stays per slot. A day stores the attributed sums, which add up over days. Never attribute daily sums.
- A change to completed days goes through `writeDays`: slots, tariffs, deletes. It deletes the rollup of these days and all later ones (battery stock) in the transaction of the change and wakes up the worker. `dailyMu` keeps such a change and the worker apart, so no day is rolled up from slots that change meanwhile. Writes to the current day take neither the lock nor touch the rollup. A meter regrouped as consumer and a backfill of slot gaps (new `fillVersion`) drop the whole rollup. Slots edited outside of evcc need both tables cleared.
- The rollup is dropped completely and rebuilt on a time zone change: when the stored zone name (`metricsDailyTZ` setting) differs from the current one, or the newest day is no local midnight anymore. Every command checks this when it opens the database, right after the time zone is configured and before anything reads the rollup. It is also rebuilt when a row has another `version` than `flowVersion` (`LoadDaily`). Every change to attribution, pricing, the fields of `flowAcc` or the stored columns has to raise `flowVersion`, otherwise past days are read with the new structure and sum up wrong. Rows written before the column count as version 0.
- Slots changed by SQL do not pass `writeDays`. `evcc metrics reset` drops the rollup then, the worker of a running evcc rebuilds it within an hour.
- All buckets are computed in Go from the local wall clock and passed to SQL as bounds. SQL never converts to local time. A day starts at the first instant of the local date, which is not midnight where daylight saving skips it. The hour repeated when daylight saving ends is one bucket.

## Tariff aggregation for charts

The tariff read path can aggregate slots per hour, day or month, returning the mean plus min and max per bucket. These aggregates are display context only. Cost figures always come from the slot-level model above.

The grid chart shows prices in a panel below the bars. The day view draws the raw 15-minute tariff. Month and year views draw the effective price per bucket, which is the bucket's cost divided by its priced energy. A plain per-day tariff average would be a constant for a fixed two-zone tariff and hide when energy was actually bought cheap or expensive. A bucket without energy falls back to the tariff average so the line stays continuous.

A price is only charted when it changes over the period. A constant price still appears in the legend and the tooltip. The legend shows the tariff range for a day and the average price paid for longer periods.

## Deciding new metrics

Before adding a number to the page:

1. Is it a metered sum or an attribution result? Label it so it does not get compared against the wrong thing.
2. What does it show when the underlying entity or tariff is absent? Hide or state coverage. No zeros that look like measurements.
3. Does it cancel errors (net delta) where per-bucket errors matter (absolute)? Pick deliberately.
4. Can slot-level pricing express it? If it needs average price times energy, it belongs in a subline, not a headline.
