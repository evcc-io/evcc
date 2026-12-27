# Chart Conventions

Design rules for charts in the UI (history, sessions, forecast, optimizer).

## Power and energy y-axes

The axis adapts to the size of the data so tick labels always read as distinct, round numbers:

1. When the peak stays below 1 kW(h), the axis shows W/Wh. Without this, every tick of a small system (e.g. balcony PV) rounds to "0 kW". Charts without data also show the W scale.
2. In W mode the axis always spans at least 1000 W(h), so small values keep a stable visual context instead of filling the full chart height.
3. Ticks are whole numbers. Only when the axis tops out between 1 and 3 kW(h) do ticks get one decimal, because whole numbers would repeat (0 / 0.5 / 1 instead of 0 / 1 / 1).
4. The axis range ends on a round number just above the peak (1, 2, 3, 4, 6 or 8 times a power of ten).

The same stepping applies to other kilo-scaled units, e.g. g/kg for CO2.

Presentation:

- Tick labels are plain numbers without a unit suffix.
- The unit appears once as a small label above the axis ("W", "kW", "Wh", "kWh") where the layout has headroom. Forecast charts omit the label and rely on the tooltip for units.
- Bidirectional charts (charge and discharge, import and export) keep their automatic range and adopt only unit and decimals.
- Overview and usage keep that automatic range in energy mode. Currency mode draws costs above the zero line and feed-in below it on overview, usage and grid. A chart whose values sit only on one side of zero is drawn positive.
- Currency ticks use two decimals below 10, three below 0.10 and four below 0.01 so small slot amounts stay distinct.

## Tooltips

- One shared look for all charts: a heading with the time or category, rows with name and value, no color swatches.
- Tooltip values carry their unit and pick it per value (auto W/kW), independent of the axis unit.
- Energy page: a header row names the columns, rows are entities. The name column appears only with more than one row, several entities add a Total. Rows follow the stack from top to bottom. Overview, usage and grid legends use the same order.
- Energy page values are energy in every period. The day view adds a "ø Power" column where there is one energy column, and charge or temperature for a single entity. Two directions (battery, grid) get one row per direction and no power column. The grid with tariff lists quantities as rows and adds "ø Power" as one of them. The page header switches energy and currency. In currency mode the same rows show money instead of energy, on every chart that has a price, with the same sign as the bar. Overview, usage and grid legends, and the grid stats, use that same sign. Additional meters stay in energy.
- Energy column labels come from `energy.direction.<group>` via `energyLabel` in `assets/js/components/Energy/groups.ts`.

## Layout

- Value axes sit on the right for bar and history charts.
- Axis units stay short (kg, g/kWh, W).
- Entities sort alphabetically so colors and order stay stable across periods. The consumption stack follows its legend instead: read from the top, others first, then the largest down to the smallest.
- Polar charts round only outer corners; ticks render under the segments.
- Bar charts do not animate.
- Energy page cards start with bars. The second view is the pattern where one hue shows (grid, production, battery, a single entity) and the treemap where several entities have a color each (consumption, charging, heating).
- Stacked bars on the Energy page: hovering a segment fades the other entities. A click opens the slot in month and year view. In the day view it focuses the entity, a second click shows all again. The pointer is a hand wherever a click acts.
