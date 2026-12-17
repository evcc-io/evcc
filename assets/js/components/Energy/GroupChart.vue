<template>
	<div class="history-chart-wrapper position-relative" :data-testid="`group-chart-${group}`">
		<div
			ref="chartEl"
			class="history-chart"
			:style="{ height: `${chartHeight}px` }"
			@pointerdown.capture="startSelection"
		></div>
		<div v-if="selection" class="selection-layer" :style="selectionStyle">
			<div class="selection-band"></div>
			<button
				type="button"
				class="selection-label btn-reset tabular"
				:aria-label="$t('energy.selection.clear', { range: selectionLabel })"
				@click="$emit('update:selection', null)"
			>
				{{ selectionLabel }} <span aria-hidden="true">×</span>
			</button>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import {
	echarts,
	axisNameStyle,
	energyGrid,
	FONT_FAMILY,
	forecastYAxis,
	lineCasing,
	tooltipStyle,
	tooltipTable,
	xAxisLabelStyle,
	boundaryAxis,
	boundarySeries,
	weekBoundaries,
	type TooltipRow,
	lineDefaults,
	hoverDot,
} from "./echarts";
import colors, {
	resolveColors,
	deviceColorMap,
	darken,
	batteryColor,
	setAlpha,
	lighterColor,
} from "@/colors";
import store from "@/store";
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import echartsChart from "@/mixins/echartsChart";
import { PERIODS } from "../Sessions/types";
import { is12hFormat } from "@/units";
import { energyLabel, hasColorPicker, isBidirectional } from "./groups";
import type { PriceBand, PriceOverlay } from "./types";
import { CURRENCY } from "@/types/evcc";
import { energyAxisScale, type EnergyAxisScale } from "@/utils/energyAxis";
import { labelStep, DAY_STEPS, MONTH_STEPS } from "@/utils/labelStep";
import { startSlotSelection, containsSlot, type SlotRange } from "@/utils/slotSelection";
import {
	slotAverage,
	summarizeSelection,
	tooltipTotals,
	type EnergySum,
	type SlotSum,
} from "./slots";
import { pointerState } from "@/utils/swipe";
import { SLOT_MS, fromParts, dateParts } from "@/utils/time";
import {
	PANEL_EXTRA,
	panelGrids,
	panelYAxis,
	priceVaries,
	slotStarts,
	socTempPanel,
	type SubPanel,
} from "./subPanel";

export interface HistorySlot {
	start: string;
	end: string;
	energy: number;
	returnEnergy: number;
	socTemp?: number; // a single slot's soc in percent or temperature
	cost?: number; // grid import, where a price exists
	pricedEnergy?: number; // kWh with a price
	returnCost?: number; // grid export, where a price exists
	pricedReturnEnergy?: number; // kWh with a price
}

export interface HistorySeries {
	title: string;
	group: string;
	data: HistorySlot[];
	// Marks a synthetic / derived series (e.g. "other consumers"). Gets a neutral
	// color and is excluded from the source-data table.
	virtual?: boolean;
	// explicit color, skips palette resolution
	color?: string;
	// socTemp holds a temperature, the entity heats instead of charging
	isTemp?: boolean;
	// Stable index into the palette, preserved across navigations even when the
	// displayed list is filtered (e.g. inactive loadpoints dropped) so an
	// entity keeps its color when navigating between periods.
	paletteIndex?: number;
}

type WithChartOption = { chartOption: Record<string, unknown> };

// Alpha (0..1) for entity at position `i` in a `n`-entity stack: top is opaque,
// each step below fades by 20%, capped at 50%.
export function stepAlpha(i: number, n: number): number {
	const step = 0.2;
	const minAlpha = 0.5;
	return Math.max(minAlpha, 1 - (n - 1 - i) * step);
}

// Multiple entities stack into one bar; grid and meter render side-by-side.
const STACKED_GROUPS: ReadonlySet<string> = new Set(["loadpoint", "consumer", "pv", "battery"]);
// the entities next to the hovered one, as faint as the treemap's other tiles
const FADED = 0.35;

export default defineComponent({
	name: "GroupChart",
	mixins: [formatter, echartsChart],
	props: {
		group: { type: String, required: true },
		color: { type: String, required: true },
		series: { type: Array as PropType<HistorySeries[]>, default: () => [] },
		overlay: { type: Array as PropType<HistorySeries[]>, default: () => [] },
		overlayColor: { type: String, default: "" },
		overlayLabel: { type: String, default: "" },
		showOverlay: { type: Boolean, default: false },
		// the gap between the overlay and the stacked sum as striped bars
		overlayGap: Boolean,
		focusedEntity: { type: Number as PropType<number | null>, default: null },
		selection: { type: Object as PropType<SlotRange | null>, default: null },
		period: { type: String as PropType<PERIODS>, required: true },
		from: { type: Date, required: true },
		to: { type: Date, required: true },
		// one value per row (energy or returnEnergy), no direction columns
		singleValue: Boolean,
		// stack entities regardless of group
		stacked: Boolean,
		// bidirectional data with an automatic range instead of a symmetric one
		autoRange: Boolean,
		height: { type: Number, default: 180 },
		// soc or temperature of the day's slots in a panel below the bars
		socTemp: Boolean,
		// import and export price per category: in the tooltip, and in a panel below
		// the bars when a price moves
		prices: { type: Object as PropType<PriceOverlay | null>, default: null },
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
		// the bands below the baseline continue the order above it in reverse, so a
		// stack reads as one column crossing zero instead of two stacks meeting there.
		// Toggling it, like the price overlay, swaps without animation
		stackThrough: Boolean,
		// stacked charts share one axis, only the last one labels it
		showXAxis: { type: Boolean, default: true },
		// what the parts above and below the baseline stand for, written along the left edge
		upperLabel: { type: String, default: "" },
		lowerLabel: { type: String, default: "" },
		// `@entity` as a prop: the pointer shows a hand only where someone listens
		onEntity: { type: Function as PropType<(s: HistorySeries) => void>, default: undefined },
	},
	emits: ["slot", "update:selection"],
	data(): {
		gesture?: AbortController;
		dismissTip?: AbortController;
		previousFocusedEntity: number | null;
		previousHoveredEntity: number | null;
		previousPeriod: PERIODS;
		previousSeriesKey: string;
		previousView: string;
		activeSlot: number | null;
		hoveredEntity: number | null;
		chartWidth: number;
	} {
		return {
			chartWidth: 0,
			gesture: undefined,
			dismissTip: undefined,
			previousFocusedEntity: this.focusedEntity as number | null,
			previousHoveredEntity: null,
			previousPeriod: this.period as PERIODS,
			previousSeriesKey: "",
			previousView: `${this.stackThrough}-${!!this.prices}`,
			activeSlot: null,
			// stable index of the entity under the pointer, the rest of the stack fades
			hoveredEntity: null,
		};
	},
	computed: {
		selectionStyle() {
			const grid = energyGrid();
			const { first, last } = this.selection!;
			const step = 100 / this.categoryTimestamps.length;
			return {
				top: grid.top + "px",
				bottom: (this.showXAxis ? grid.bottom : 4) + "px",
				left: grid.left + "px",
				right: grid.right + "px",
				"--start": first * step + "%",
				"--width": (last - first + 1) * step + "%",
			};
		},
		selectedSlots() {
			if (!this.selection) return null;
			const { first, last } = this.selection;
			// The next bar starts at the exclusive end, even across a clock change.
			const starts = this.categoryTimestamps;
			const from = starts[first]!;
			const to = starts[last + 1] ?? this.to.getTime();
			const length = last - first + 1;
			const isDay = this.period === PERIODS.DAY;
			const isMonth = this.period === PERIODS.MONTH;
			const now = Date.now();
			const completeTo =
				isDay || to <= now ? to : (starts.filter((t) => t <= now).at(-1) ?? from);
			const actual = summarizeSelection(
				this.series,
				from,
				to,
				completeTo,
				this.focusedEntity
			);
			const forecast = this.showOverlay
				? summarizeSelection(this.overlay, from, to, completeTo)
				: null;
			const partial = actual.minCount < length;
			const partialForecast = forecast !== null && forecast.minCount < length;
			const count = actual.completed.count;
			let note = isDay
				? this.fmtDurationLong((length * SLOT_MS) / 1000, "short")
				: this.fmtDurationParts(isMonth ? { days: length } : { months: length });
			if (isDay && (partial || partialForecast || actual.partialCost)) {
				note += ` · ${this.$t("energy.selection.partial")}`;
			}
			if (!isDay && count > 0 && count < length) {
				const key = isMonth
					? "energy.selection.averageDays"
					: "energy.selection.averageMonths";
				note += ` · ø ${this.$t(key, count)}`;
			}
			if (!isDay && actual.partialCost)
				note += `\n${this.$t("energy.selection.partialPrices")}`;
			return {
				...actual,
				length,
				partial,
				forecast: forecast?.totals.size ? forecast.energy : null,
				completedForecast: forecast?.completed,
				partialForecast,
				averageLabel:
					!isDay && (count || forecast?.completed.count)
						? `ø ${this.$t(isMonth ? "energy.selection.perDay" : "energy.selection.perMonth")}`
						: undefined,
				note,
			};
		},
		selectionLabel(): string {
			if (!this.selection) return "";
			const { first, last } = this.selection;
			const date = (index: number) => new Date(this.categoryTimestamps[index]!);
			if (this.period === PERIODS.DAY) {
				return this.fmtTimeSlot(date(first), (last - first + 1) * SLOT_MS);
			}
			const label = (index: number) =>
				this.period === PERIODS.MONTH
					? this.fmtDayMonth(date(index))
					: this.fmtMonth(date(index), true);
			return first === last ? label(first) : `${label(first)} – ${label(last)}`;
		},
		// In day view a slot is 15 minutes of energy (kWh). Display as
		// average power (kW): 15 min slot ⇒ kW = kWh × 4.
		valueFactor(): number {
			return this.period === PERIODS.DAY ? 4 : 1;
		},
		stackEntities(): boolean {
			return this.stacked || STACKED_GROUPS.has(this.group);
		},
		// Peak of stacked per-slot sums, incl. overlay when shown so its line isn't
		// clipped. Bidirectional: pos/neg separately.
		hasSlots(): boolean {
			return this.series.some((s) => s.data.length > 0);
		},
		axisPeak(): number {
			const factor = this.valueFactor;
			// Stacked groups: sum entities per slot. Unstacked (grid, meter): max per entity.
			const peak = (series: HistorySeries[], pick: (slot: HistorySlot) => number) => {
				if (this.stackEntities) {
					const sums = new Map<string, number>();
					for (const s of series) {
						for (const slot of s.data) {
							sums.set(slot.start, (sums.get(slot.start) || 0) + pick(slot) * factor);
						}
					}
					let max = 0;
					for (const v of sums.values()) if (v > max) max = v;
					return max;
				}
				let max = 0;
				for (const s of series) {
					for (const slot of s.data) {
						const v = pick(slot) * factor;
						if (v > max) max = v;
					}
				}
				return max;
			};
			if (this.isBidirectional) {
				return Math.max(
					peak(this.visibleSeries, (slot) => Math.abs(slot.energy)),
					peak(this.visibleSeries, (slot) => Math.abs(slot.returnEnergy))
				);
			}
			const overlay = this.showOverlay ? this.overlay : [];
			return Math.max(
				peak(this.visibleSeries, (slot) => slot.energy),
				peak(overlay, (slot) => slot.energy)
			);
		},
		// axisPeak is in kW(h), the shared scale works in W(h)
		axisScale(): EnergyAxisScale {
			return energyAxisScale(this.axisPeak * 1000);
		},
		useSmallUnit(): boolean {
			return this.axisScale.unit === POWER_UNIT.W;
		},
		axisLimit(): number {
			return this.axisScale.limit / 1000;
		},
		unit(): "W" | "Wh" | "kW" | "kWh" {
			if (this.period === PERIODS.DAY) return this.useSmallUnit ? "W" : "kW";
			return this.useSmallUnit ? "Wh" : "kWh";
		},
		// Picker groups have many entity colors, so use a neutral tooltip background.
		tooltipColor(): string {
			if (hasColorPicker(this.group)) {
				return colors.text || this.color;
			}
			return this.color;
		},
		visibleSeries(): HistorySeries[] {
			if (this.focusedEntity === null) return this.series;
			const idx = this.focusedEntity;
			return this.series.filter((s, i) => (s.paletteIndex ?? i) === idx);
		},
		isBidirectional(): boolean {
			return isBidirectional(this.group, this.series);
		},
		// grid export goes up like the overview's export band, import hangs below
		mirrored(): boolean {
			return this.group === "grid";
		},
		// day view axis follows the meter convention: grid import and battery discharge are positive
		powerSign(): number {
			return this.group === "grid" || this.group === "battery" ? -1 : 1;
		},
		// day view: soc or temperature per category from the first visible series carrying it
		socTempValues(): (number | null)[] | null {
			if (this.period !== PERIODS.DAY || !this.socTemp) return null;
			const source = this.socTempSource;
			if (!source) return null;
			const out: (number | null)[] = this.categoryKeys.map(() => null);
			for (const slot of source.data) {
				const idx = this.categoryKeys.indexOf(
					this.timestampKey(new Date(slot.start).getTime())
				);
				if (idx >= 0) out[idx] = slot.socTemp ?? null;
			}
			return out;
		},
		// below the bars: soc or temperature of the day as line and area, or the grid prices
		subPanel(): SubPanel | null {
			if (!this.socTempValues) return this.pricePanel;
			const isTemp = this.socTempIsTemp;
			const source = this.socTempSource ? this.series.indexOf(this.socTempSource) : -1;
			return socTempPanel(
				this.socTempValues,
				this.entryColors[source] || this.color,
				isTemp,
				(v) => (isTemp ? this.fmtNumber(v, 0, "celsius") : this.fmtPercentage(v))
			);
		},
		chartHeight(): number {
			return this.height + (this.subPanel ? PANEL_EXTRA : 0);
		},
		// the baseline splits the plot, a label for each side that has data. Pinned to
		// the plot's corners so they stay put between periods: read bottom up, the
		// upper label ends at the top, the lower one starts at the bottom
		sideLabels(): Record<string, unknown>[][] {
			const has = (key: "energy" | "returnEnergy") =>
				this.series.some((s) => s.data.some((slot) => slot[key] > 0));
			const [up, down] = this.upperFirst<"energy" | "returnEnergy">([
				"energy",
				"returnEnergy",
			]);
			// each area runs from the baseline to its axis end (an infinite value is
			// clipped to it) and carries its label on the outer corner: at the left edge of
			// the grid's inset, and shifted along the rotated text
			// (positive is up) to the chart's own top and bottom
			return [
				...(this.upperLabel && has(up)
					? [
							[
								{
									name: this.upperLabel,
									yAxis: 0,
									label: {
										position: [-30, "0%"],
										align: "right",
										offset: [28, 0],
									},
								},
								{ yAxis: Infinity },
							],
						]
					: []),
				...(this.lowerLabel && has(down)
					? [
							[
								{
									name: this.lowerLabel,
									yAxis: 0,
									label: {
										position: [-30, "100%"],
										align: "left",
										// a panel below has its own axis labels in the inset
										offset: [this.subPanel ? 0 : -17, 0],
									},
								},
								{ yAxis: -Infinity },
							],
						]
					: []),
			];
		},
		// tooltip rows by stable entity index. A stack reads top down: what stacks
		// upwards in reverse series order, then what hangs below the baseline, which
		// continues that order when stacked through
		rowOrder(): number[] {
			const rows = this.series.map((s, i) => ({
				idx: s.paletteIndex ?? i,
				up: s.data.some((slot) => slot.energy > 0),
			}));
			if (!this.stackEntities) return rows.map((r) => r.idx);
			const below = rows.filter((r) => !r.up);
			const order = [
				...rows.filter((r) => r.up).reverse(),
				...(this.stackThrough ? below.reverse() : below),
			].map((r) => r.idx);
			// one row per entity, series may share an index
			return [...new Set(order)];
		},
		// another view of the same data: stack order or the price overlay toggled
		viewKey(): string {
			return `${this.stackThrough}-${!!this.prices}-${this.overlayGap}`;
		},
		// the prices that move over the period, zoomed into their range. A constant price
		// is only in the tooltip
		pricePanel(): SubPanel | null {
			const known = (v: (number | null)[]) => v.filter((x): x is number => x !== null);
			const lo = (band: PriceBand) => Math.min(...known(band.lo));
			const hi = (band: PriceBand) => Math.max(...known(band.hi));
			const bands: { key: string; band: PriceBand; color: string }[] = [];
			const add = (key: string, band: PriceBand | undefined, color: string) => {
				if (band && priceVaries(band)) bands.push({ key, band, color });
			};
			add("import", this.prices?.import, colors.price || "");
			add("feedin", this.prices?.feedin, colors.export || "");
			if (!bands.length) return null;
			const min = Math.min(...bands.map(({ band }) => lo(band)));
			const max = Math.max(...bands.map(({ band }) => hi(band)));
			const series = ({ key, band, color }: (typeof bands)[number]) => ({
				id: `price-${key}`,
				name: `price-${key}`,
				type: "line",
				xAxisIndex: 2,
				yAxisIndex: 1,
				data: slotStarts(band.avg),
				// a price holds for its whole slot, until the next slot's start
				step: "end",
				// the area would sweep in whenever the chart comes back from the pattern
				animation: false,
				// the hover dot sits on the slot's center, see the dot series
				symbol: "none",
				emphasis: { disabled: true },
				lineStyle: { ...lineDefaults, color },
				// glow fading out below the line, like the price forecast
				areaStyle: {
					color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
						{ offset: 0, color: lighterColor(color) || color },
						{ offset: 0.75, color: setAlpha(color, "00") || color },
						{ offset: 1, color: setAlpha(color, "00") || color },
					]),
				},
				z: 4,
			});
			// the stepped line has its points on the slot boundaries, so its hover dot would sit
			// at the start of the slot. This line is invisible and carries the dot on the center
			const dot = ({ key, band, color }: (typeof bands)[number]) => ({
				id: `price-${key}-dot`,
				name: `price-${key}-dot`,
				type: "line",
				xAxisIndex: 2,
				yAxisIndex: 1,
				data: band.avg.map((v, i) => [i, v]),
				animation: false,
				...hoverDot(color, { opacity: 0 }),
				lineStyle: { opacity: 0 },
				z: 5,
			});
			return {
				track: "transparent",
				series: bands.flatMap((b) => [series(b), dot(b)]),
				xAxis: { ...boundaryAxis(this.categoryTimestamps.length), gridIndex: 1 },
				// the exact price range, currencies differ too much for rounding rules
				yAxis: panelYAxis(min, max, (v) => this.fmtPricePerKWh(v, this.currency, true)),
			};
		},
		socTempIsTemp(): boolean {
			return !!this.socTempSource?.isTemp;
		},
		socTempSource(): HistorySeries | undefined {
			return this.visibleSeries.find((s) => s.data.some((slot) => slot.socTemp != null));
		},
		categoryTimestamps(): number[] {
			// months and days in wall clock steps. A day in elapsed 15-minute slots, so a
			// daylight saving change adds or drops an hour instead of merging two
			const next = (t: Date) => {
				if (this.period === PERIODS.DAY) return new Date(t.getTime() + SLOT_MS);
				const { year, month, day } = dateParts(t);
				if (this.period === PERIODS.YEAR) return fromParts(year, month + 1, 1);
				return fromParts(year, month, day + 1);
			};
			const out: number[] = [];
			const end = this.to.getTime();
			for (let cursor = this.from; cursor.getTime() < end; cursor = next(cursor)) {
				out.push(cursor.getTime());
			}
			return out;
		},
		// Per-period stable keys so echarts treats positions as the SAME category
		// across navigations (year→year: 12 month keys; day→day: 96 slot keys),
		// which lets the diff animate value transitions instead of replacing bars.
		categoryKeys(): string[] {
			return this.categoryTimestamps.map((t) => this.timestampKey(t));
		},
		// Which category slots carry a bar, so hover can skip empty slots.
		slotsWithData(): boolean[] {
			const index = new Map(this.categoryKeys.map((k, i) => [k, i]));
			const has = Array.from({ length: this.categoryKeys.length }, () => false);
			for (const s of this.visibleSeries) {
				for (const slot of s.data) {
					if (slot.energy <= 0 && (!this.isBidirectional || slot.returnEnergy <= 0))
						continue;
					const idx = index.get(this.timestampKey(new Date(slot.start).getTime()));
					if (idx !== undefined) has[idx] = true;
				}
			}
			return has;
		},
		entryColors(): string[] {
			// Picker groups color per entity; pv/battery use darker steps of the group color.
			if (hasColorPicker(this.group)) {
				const mutedColor = colors.muted || this.color;
				const titles: string[] = [];
				for (const s of this.series) {
					if (!s.virtual && !titles.includes(s.title)) titles.push(s.title);
				}
				const palette = resolveColors(titles, deviceColorMap(store.state.deviceColors));
				return this.series.map((s) => {
					if (s.color) return s.color;
					// Virtual "other consumers" entity renders in a neutral gray to set
					// it apart from explicit meter entities.
					if (s.virtual) return mutedColor;
					return palette[s.title] || this.color;
				});
			}
			if (this.group === "battery") {
				return this.series.map((s, i) => batteryColor(s.paletteIndex ?? i));
			}
			if (this.series.length <= 1) return [this.color];
			return this.series.map((_, i) => darken(this.color, stepAlpha(i, this.series.length)));
		},
		echartsSeries() {
			const cats = this.categoryKeys;
			const index = new Map<string, number>();
			cats.forEach((k, i) => index.set(k, i));
			const slotKey = (start: string) => this.timestampKey(new Date(start).getTime());
			const radius = 2;
			const factor = this.valueFactor;
			const mirror = this.mirrored ? -1 : 1;
			const capUp = [radius, radius, 0, 0];
			const capDown = [0, 0, radius, radius];

			const result: Record<string, unknown>[] = [];

			// Always render overlay slot (line series) so series structure is stable;
			// data is all-null when toggled off.
			const overlayValues: (number | null)[] = Array.from(
				{ length: cats.length },
				() => null
			);
			if (this.showOverlay && this.overlay.length) {
				for (const s of this.overlay) {
					for (const slot of s.data) {
						const idx = index.get(slotKey(slot.start));
						if (idx === undefined) continue;
						overlayValues[idx] = (overlayValues[idx] || 0) + slot.energy * factor;
					}
				}
			}
			const overlayCol = this.overlayColor || this.color;
			// the gap bars come on top of the line
			const gap = this.overlayGap && this.showOverlay;
			const overlay = {
				id: "overlay",
				name: this.overlayLabel || "overlay",
				type: "line",
				data: overlayValues,
				smooth: true,
				...hoverDot(overlayCol),
				connectNulls: true,
				lineStyle: { color: overlayCol, ...lineDefaults },
				z: 4,
			};
			const casing = lineCasing(overlay, 3);
			// a line through slot centers stops half a slot short of the plot edges: its
			// first and last value repeated out to them on the boundary axis
			const edges = (line: Record<string, unknown>) => {
				const edge = (i: number, x: number) =>
					overlayValues[i] == null
						? []
						: [
								{
									...line,
									id: `${line["id"]}-edge${i}`,
									xAxisIndex: 1,
									data: [
										[x, overlayValues[i]],
										[i, overlayValues[i]],
									],
									symbol: "none",
									silent: true,
									emphasis: { disabled: true },
								},
							];
				const last = overlayValues.length - 1;
				return [...edge(0, -0.5), ...edge(last, last + 0.5)];
			};
			// the side labels ride on the overlay, not on its casing
			result.push(casing, {
				...overlay,
				...(this.sideLabels.length
					? {
							// invisible areas above and below the baseline, each carrying its label
							markArea: {
								silent: true,
								itemStyle: { color: "transparent" },
								label: {
									rotate: 90,
									verticalAlign: "middle",
									color: colors.muted || "",
									fontSize: 10,
									opacity: 0.75,
								},
								data: this.sideLabels,
							},
						}
					: {}),
			});
			// grid 0 only has the boundary axis without a panel
			result.push(
				...(this.subPanel ? this.subPanel.series : [...edges(casing), ...edges(overlay)])
			);

			// Always render import + export series per entity, even if one direction
			// is empty (null-filled). Stable series ids/structure across renders so
			// echarts can animate value transitions instead of redrawing from zero.
			// Build value arrays per entity first so we can determine, per slot,
			// which entity is the *visible* top/bottom of the stack — that one
			// gets the rounded cap even if higher-index entities are zero/null.
			const energyByEntity: (number | null)[][] = [];
			const returnEnergyByEntity: (number | null)[][] = [];
			this.series.forEach((s, i) => {
				const energyValues: (number | null)[] = Array.from(
					{ length: cats.length },
					() => null
				);
				const returnEnergyValues: (number | null)[] = Array.from(
					{ length: cats.length },
					() => null
				);
				const hidden =
					this.focusedEntity !== null && this.focusedEntity !== (s.paletteIndex ?? i);
				if (!hidden) {
					for (const slot of s.data) {
						const idx = index.get(slotKey(slot.start));
						if (idx === undefined) continue;
						if (slot.energy > 0) energyValues[idx] = slot.energy * factor;
						// non-bidirectional groups ignore return energy
						if (this.isBidirectional && slot.returnEnergy > 0)
							returnEnergyValues[idx] = -slot.returnEnergy * factor;
					}
				}
				energyByEntity.push(energyValues);
				returnEnergyByEntity.push(returnEnergyValues);
			});
			// gap view: what the stack came to, then the bars end at the overlay. Where it
			// fell short of them, the stripes take their upper part
			const sums = cats.map((_, idx) =>
				energyByEntity.reduce((acc, values) => acc + (values[idx] ?? 0), 0)
			);
			// a slot without an overlay value takes what the line shows there: the way
			// between its neighbours. Bars would stick out of the stripes otherwise
			const known = overlayValues.flatMap((v, i) => (v == null ? [] : [i]));
			const gapValues = (gap ? overlayValues : []).map((o, idx) => {
				if (o != null) return o;
				const before = known.filter((i) => i < idx).pop();
				const after = known.find((i) => i > idx);
				if (before === undefined || after === undefined) return null;
				const from = overlayValues[before]!;
				const share = (idx - before) / (after - before);
				return from + (overlayValues[after]! - from) * share;
			});
			if (gap) {
				gapValues.forEach((o, idx) => {
					let left = o ?? Infinity;
					for (const values of energyByEntity) {
						const v = values[idx];
						if (v == null) continue;
						values[idx] = Math.min(v, left) || null;
						left -= values[idx] ?? 0;
					}
				});
			}
			// Per slot: index of the topmost (largest i) entity with a non-zero
			// value. -1 = no entity has data at that slot.
			const topEnergyPerSlot: number[] = Array.from({ length: cats.length }, () => -1);
			const topReturnEnergyPerSlot: number[] = Array.from({ length: cats.length }, () => -1);
			for (let i = 0; i < this.series.length; i++) {
				for (let idx = 0; idx < cats.length; idx++) {
					if ((energyByEntity[i]![idx] ?? 0) > 0) topEnergyPerSlot[idx] = i;
					// stacked through, the first entity with data is the deepest
					if (
						(returnEnergyByEntity[i]![idx] ?? 0) < 0 &&
						(!this.stackThrough || topReturnEnergyPerSlot[idx] === -1)
					)
						topReturnEnergyPerSlot[idx] = i;
				}
			}

			// hover lightens the active slot's bars (onChartMouseMove), like the sessions
			// charts; silent stops single-segment highlight
			const barEmphasis = { silent: true };
			// the gap bars sit on the entity bars, not beside them
			const barGap = gap ? "-100%" : "10%";
			const returnSeries: Record<string, unknown>[] = [];
			this.series.forEach((s, i) => {
				const c = this.entryColors[i] || this.color;
				const returnEnergyColor =
					(s.group === "grid" && colors.export) ||
					(s.group === "battery" ? setAlpha(c, "cc") || c : c);
				const energyValues = energyByEntity[i]!;
				const returnEnergyValues = returnEnergyByEntity[i]!;
				const energyName =
					this.series.length > 1 || this.isBidirectional
						? this.directionLabel(s, "energy")
						: this.singleEntityName(s);
				const returnEnergyName = this.directionLabel(s, "returnEnergy");
				// Same stack name for import and export means they share one x slot
				// (positive values stack up, negative stack down, no width penalty).
				const stackName = this.stackEntities ? `group-${this.group}` : `entity-${i}`;
				// Rounded cap goes on the visible top/bottom per slot: non-stacked bars
				// always cap; stacked groups cap the topmost non-zero entity so an empty
				// top entity doesn't drop the rounding; a focused entity is solo.
				const stableIdx = s.paletteIndex ?? i;
				const opacity =
					this.hoveredEntity !== null && this.hoveredEntity !== stableIdx ? FADED : 1;
				const energyData: (
					| number
					| null
					| { value: number; itemStyle: { borderRadius: number[] } }
				)[] = energyValues.map((v, idx) => {
					if (v == null) return v;
					const isTop =
						!this.stackEntities ||
						topEnergyPerSlot[idx] === i ||
						this.focusedEntity === stableIdx;
					const value = v * mirror;
					if (!isTop) return value;
					return { value, itemStyle: { borderRadius: mirror > 0 ? capUp : capDown } };
				});
				const returnEnergyData: (
					| number
					| null
					| { value: number; itemStyle: { borderRadius: number[] } }
				)[] = returnEnergyValues.map((v, idx) => {
					if (v == null) return v;
					const isBottom =
						!this.stackEntities ||
						topReturnEnergyPerSlot[idx] === i ||
						this.focusedEntity === stableIdx;
					const value = v * mirror;
					if (!isBottom) return value;
					return { value, itemStyle: { borderRadius: mirror > 0 ? capDown : capUp } };
				});
				result.push({
					id: `entity-${stableIdx}-${i}-energy`,
					name: energyName,
					type: "bar",
					stack: stackName,
					data: energyData,
					itemStyle: { color: c, opacity, borderRadius: [0, 0, 0, 0] },
					barCategoryGap: "25%",
					barGap,
					...barEmphasis,
				});
				(this.stackThrough ? returnSeries : result).push({
					id: `entity-${stableIdx}-${i}-returnEnergy`,
					name: returnEnergyName,
					type: "bar",
					stack: stackName,
					data: returnEnergyData,
					itemStyle: { color: returnEnergyColor, opacity, borderRadius: [0, 0, 0, 0] },
					barCategoryGap: "25%",
					barGap,
					...barEmphasis,
				});
			});
			result.push(...returnSeries.reverse());

			if (gap) {
				// from the lower to the higher of overlay and stacked sum, on a hidden base
				const span = (pick: (o: number, sum: number) => number) =>
					gapValues.map((o, idx) => (o == null ? null : pick(o, sums[idx] ?? 0)));
				const shared = {
					type: "bar",
					stack: "overlay-gap",
					barCategoryGap: "25%",
					barGap,
					z: 5,
					...barEmphasis,
				};
				result.push(
					{
						...shared,
						id: "overlay-gap-base",
						data: span(Math.min),
						itemStyle: { color: "transparent" },
					},
					{
						...shared,
						id: "overlay-gap",
						name: this.overlayLabel,
						data: span((o, sum) => Math.abs(o - sum)),
						// in place of the bar's upper part or above it
						itemStyle: {
							color: "transparent",
							borderRadius: radius,
							decal: {
								color: overlayCol,
								dashArrayX: [1, 0],
								dashArrayY: [2, 1],
								rotation: -Math.PI / 4,
							},
						},
					}
				);
			}

			return result;
		},
		labelStep(): number {
			if (this.period === PERIODS.DAY) {
				// wider "4 PM" labels need more room
				return labelStep(24, this.chartWidth, DAY_STEPS, is12hFormat() ? 56 : 40);
			}
			return labelStep(31, this.chartWidth, MONTH_STEPS);
		},
		labelForTimestamp(): (t: number) => string {
			if (this.period === PERIODS.DAY) {
				// Skip 00:00 so the chart can align with the section title on the left.
				const stepHours = this.labelStep;
				return (t: number) => {
					const { hour, minute } = dateParts(t);
					if (minute !== 0 || hour === 0 || hour % stepHours !== 0) return "";
					return this.hourShort(new Date(t));
				};
			}
			if (this.period === PERIODS.MONTH) {
				const step = this.labelStep;
				return (t: number) => {
					const { day } = dateParts(t);
					return (day - 1) % step === 0 ? `${day}` : "";
				};
			}
			// YEAR: single letters when twelve short month names would touch
			return this.chartWidth < 640
				? (t: number) => this.fmtMonthNarrow(new Date(t))
				: (t: number) => this.fmtMonth(new Date(t), true);
		},
		// tooltip column headers: the group's energy, per direction when it has two
		energyHeaders(): string[] {
			const label = (direction: "energy" | "returnEnergy") =>
				energyLabel((key) => this.$t(key), this.group, this.series[0]?.isTemp, direction);
			return this.isBidirectional && !this.singleValue
				? this.upperFirst([label("energy"), label("returnEnergy")])
				: [label("energy")];
		},
		tooltipDateLabel(): (t: number) => string {
			if (this.period === PERIODS.DAY) {
				return (t) => this.fmtTimeSlot(new Date(t), SLOT_MS);
			}
			if (this.period === PERIODS.MONTH) {
				return (t) => this.fmtDayMonth(new Date(t));
			}
			return (t) => this.fmtMonthYear(new Date(t));
		},
		chartOption(): Record<string, unknown> {
			const cats = this.categoryTimestamps;
			const keys = this.categoryKeys;
			const formatLabel = this.labelForTimestamp;
			const tooltipDate = this.tooltipDateLabel;
			// the sub panel owns axis index 1 and only exists in the day view
			const weekMarkers = this.period === PERIODS.MONTH && !this.subPanel;
			const barGrid = {
				...energyGrid(),
				...(this.showXAxis ? {} : { bottom: 4 }),
			};
			const xAxisLabel = {
				...xAxisLabelStyle(),
				show: this.showXAxis,
				hideOverlap: false,
				interval: 0,
				formatter: (_value: string, index: number) => formatLabel(cats[index] ?? 0),
			};
			const barXAxis = {
				type: "category",
				data: keys,
				axisLine: this.isBidirectional
					? {
							show: true,
							onZero: true,
							lineStyle: { color: colors.muted || "", width: 1 },
						}
					: { show: false },
				axisTick: { show: false },
				splitLine: { show: false },
				// with a panel the labels sit below it
				axisLabel: this.subPanel ? { show: false } : xAxisLabel,
			};
			return {
				animation: true,
				animationDuration: 0,
				animationDurationUpdate: 400,
				textStyle: { fontFamily: FONT_FAMILY },
				// the bars stay grid 0, the panel sits below them as grid 1
				grid: this.subPanel ? panelGrids(barGrid, this.subPanel.track) : barGrid,
				// one pointer and tooltip across both grids
				axisPointer: { link: [{ xAxisIndex: "all" }] },
				tooltip: {
					trigger: "axis",
					// transparent shadow snaps to slots without a band; triggerEmphasis off, the slot is highlighted in onChartMouseMove
					axisPointer: {
						type: "shadow",
						triggerEmphasis: false,
						shadowStyle: { color: "transparent" },
					},
					...tooltipStyle(this.tooltipColor),
					hideDelay: 0,
					formatter: (
						params: {
							value: number | null;
							seriesName: string;
							seriesId: string;
							dataIndex: number;
						}[]
					) => {
						if (!params?.length) return "";
						const first = params.find((p) => p.dataIndex != null);
						if (!first) return "";
						const range = containsSlot(this.selection, first.dataIndex)
							? this.selection
							: null;
						const selected = range ? this.selectedSlots : null;
						if (selected && !selected.totals.size && selected.forecast == null)
							return "";
						if (!selected && !params.some((p) => p.value != null)) return "";
						const ts = cats[first.dataIndex];
						if (ts == null) return "";
						const head = selected ? this.selectionLabel : tooltipDate(ts);

						const totals = selected?.totals ?? tooltipTotals(params, this.valueFactor);
						// Always list every visible entity, even when its values for
						// this slot are zero or missing — keeps the tooltip layout
						// stable across slots.
						const entityKeys =
							this.focusedEntity !== null ? [this.focusedEntity] : this.rowOrder;
						const nameByKey = new Map(
							this.series.map((s, i) => [s.paletteIndex ?? i, s.title])
						);
						const several = this.series.length > 1 && this.focusedEntity === null;
						const twoCols = this.isBidirectional && !this.singleValue;
						// bar values are average power in the day view, the tooltip shows energy
						const factor = this.valueFactor / (selected?.length ?? 1);
						const showPower = this.period === PERIODS.DAY && !selected?.partial;
						const withPower = showPower && !twoCols;
						// A single value covers both sides when a sink draws from above and below.
						const columns = ({ energy, returnEnergy }: EnergySum) =>
							twoCols
								? this.upperFirst([energy, returnEnergy])
								: [energy + (this.isBidirectional ? returnEnergy : 0)];
						const rowValues = entityKeys.map((key) =>
							columns(totals.get(key) ?? { energy: 0, returnEnergy: 0 }).map(
								(v) => v * 1000
							)
						);
						// one unit per column kind, based on the largest row value (not the total)
						const peak = Math.max(0, ...rowValues.flat());
						const energyUnit = this.getPowerUnit(peak);
						const powerUnit = this.getPowerUnit(peak * factor);
						const cells = (wh: number[], power = withPower) => [
							...wh.map((v) => this.fmtWh(v, energyUnit)),
							...(power ? wh.map((v) => this.fmtW(v * factor, powerUnit)) : []),
						];

						// the overlay line's value in this slot, e.g. the solar forecast
						const overlay = params.find((p) => p.seriesId === "overlay")?.value;
						const forecast = selected
							? selected.forecast
							: overlay == null
								? null
								: overlay / this.valueFactor;
						const hovered = this.hoveredEntity;
						const rows: TooltipRow[] = [];
						const averageLabel = selected?.averageLabel;
						const addEnergyRow = (row: TooltipRow, completed?: SlotSum) => {
							rows.push(row);
							if (!averageLabel || !selected) return;
							const average = slotAverage(completed);
							if (!average) return;
							const values = columns(average).map((v) => this.fmtKWh(v));
							if (
								row.name &&
								completed &&
								completed.count !== selected.completed.count
							) {
								row.name = `${row.name} (${completed.count}/${selected.length})`;
							}
							if (twoCols) {
								row.name ??= this.$t("sessions.total");
								rows.push({ name: averageLabel, values, total: row.total });
							} else {
								row.values.push(...values);
							}
						};
						for (const [rowIndex, key] of entityKeys.entries()) {
							const row: TooltipRow = {
								dim: several && hovered !== null && hovered !== key,
								active: several && hovered === key,
								values:
									selected && !totals.has(key)
										? [""]
										: cells(rowValues[rowIndex] ?? []),
							};
							if (several) row.name = nameByKey.get(key) ?? "";
							else if (this.prices) row.name = this.$t("energy.grid.energy");
							else if (forecast != null)
								row.name = this.singleEntityName(this.visibleSeries[0]!);
							addEnergyRow(row, selected?.completed.totals.get(key));
						}
						// soc or temperature of the one entity shown, as its own column
						const socTempValues = several ? null : this.socTempValues;
						if (socTempValues) {
							const format = (v: number | null | undefined) =>
								v == null
									? ""
									: this.socTempIsTemp
										? this.fmtTemperature(v)
										: this.fmtPercentage(v);
							const values = range
								? socTempValues
										.slice(range.first, range.last + 1)
										.filter((v) => v != null)
								: [];
							const value =
								values.length > 1
									? this.socTempIsTemp
										? [Math.min(...values), Math.max(...values)]
												.map(format)
												.join(" – ")
										: [values[0], values.at(-1)].map(format).join(" → ")
									: format(range ? values[0] : socTempValues[first.dataIndex]);
							rows[0]?.values.push(value);
						}
						const sums = (rowValues[0] ?? []).map((_, col) =>
							rowValues.reduce((acc, row) => acc + (row[col] ?? 0), 0)
						);
						if (this.prices) {
							// its rows are quantities, the power fits in as one more
							if (showPower) {
								rows.push({
									name: `ø ${this.$t("energy.socTemp.power")}`,
									values: sums.map((v) => this.fmtW(v * factor, powerUnit)),
								});
							}
							const { import: imported, feedin } = this.prices;
							const money = (v?: number | null) =>
								v == null ? "" : this.fmtMoneyWithSymbol(v, this.currency);
							const price = (v?: number | null) =>
								v == null ? "" : this.fmtPricePerKWh(v, this.currency);
							const amounts = this.upperFirst([
								money(selected ? selected.cost : imported?.cost?.[first.dataIndex]),
								money(
									selected ? selected.returnCost : feedin?.cost?.[first.dataIndex]
								),
							]);
							if (amounts.some((v) => v !== "")) {
								rows.push({ name: this.$t("energy.grid.amount"), values: amounts });
							}
							const prices = this.upperFirst([
								price(selected ? selected.price : imported?.avg[first.dataIndex]),
								price(
									selected ? selected.returnPrice : feedin?.avg[first.dataIndex]
								),
							]);
							if (prices.some((v) => v !== "")) {
								rows.push({
									name:
										this.period === PERIODS.DAY && !selected
											? this.$t("energy.grid.price")
											: `ø ${this.$t("energy.grid.price")}`,
									values: prices,
								});
							}
						}
						if (several) {
							addEnergyRow(
								{
									name: this.$t("sessions.total"),
									values: cells(sums),
									total: true,
								},
								selected?.completed
							);
						}
						// below the separator, it is not part of the sum
						if (forecast != null) {
							addEnergyRow(
								{
									name: this.overlayLabel,
									values: cells(
										[forecast * 1000],
										withPower && !selected?.partialForecast
									),
									total: true,
								},
								selected?.completedForecast
							);
						}
						const headers = [
							...this.energyHeaders,
							...(withPower ? [`ø ${this.$t("energy.socTemp.power")}`] : []),
							...(averageLabel && !twoCols ? [averageLabel] : []),
							...(socTempValues
								? [
										this.$t(
											`energy.socTemp.${this.socTempIsTemp ? "temperature" : "soc"}`
										),
									]
								: []),
						];
						return tooltipTable(head, rows, headers, selected?.note);
					},
				},
				xAxis: this.subPanel
					? [
							barXAxis,
							{
								...barXAxis,
								gridIndex: 1,
								axisLine: { show: false },
								axisLabel: xAxisLabel,
							},
							this.subPanel.xAxis,
						]
					: [barXAxis, boundaryAxis(cats.length)],
				yAxis: [
					forecastYAxis({
						// automatic range must be allowed below zero for the export band
						...(this.autoRange && this.isBidirectional ? { min: undefined } : {}),
						...(this.isBidirectional && this.axisLimit > 0 && !this.autoRange
							? {
									min: -this.axisLimit,
									max: this.axisLimit,
									interval: this.axisLimit / 2,
								}
							: this.useSmallUnit
								? { max: this.axisLimit, interval: this.axisLimit / 4 }
								: {}),
						position: "right",
						splitNumber: 3,
						splitLine: {
							showMinLine: true,
							showMaxLine: true,
							lineStyle: { color: colors.border || "" },
						},
						// without series the scale is made up, only its lines show
						name: this.hasSlots ? this.unit : "",
						...axisNameStyle(),
						axisLabel: {
							show: this.hasSlots,
							color: colors.muted || "",
							hideOverlap: true,
							formatter: (v: number): string => {
								const { unit, digits } = this.axisScale;
								// longer periods show energy amounts, unsigned
								return this.period === PERIODS.DAY
									? this.fmtW(
											(v * this.powerSign || 0) * 1000,
											unit,
											false,
											digits
										)
									: this.fmtWh(Math.abs(v) * 1000, unit, false, digits);
							},
						},
					}),
					...(this.subPanel ? [this.subPanel.yAxis] : []),
				],
				series: [
					...this.echartsSeries,
					...(weekMarkers
						? [
								boundarySeries(
									weekBoundaries(this.from, cats.length, store.state?.country)
								),
							]
						: []),
				],
			};
		},
	},
	watch: {
		categoryTimestamps() {
			this.gesture?.abort();
		},
		selection() {
			if (!this.selection) this.hideSelectionTip();
		},
		// under a resting pointer the bars change, it may be on another entity now
		series() {
			this.hoveredEntity = null;
		},
		focusedEntity() {
			this.hoveredEntity = null;
		},
	},
	mounted() {
		const zr = this.chart?.getZr();
		zr?.on("mousemove", this.onChartMouseMove);
		zr?.on("globalout", this.clearHover);
	},
	beforeUnmount() {
		this.gesture?.abort();
		this.dismissTip?.abort();
	},
	methods: {
		startSelection(event: PointerEvent) {
			this.gesture = startSlotSelection(event, this.slotAt, this.selection, (range) =>
				this.$emit("update:selection", range)
			);
		},
		slotAt(x: number, y: number, dragging: boolean): number | undefined {
			if (!this.chart || !this.hasSlots) return;
			if (!dragging && !this.inPlot([x, y])) return;
			const [index] = this.chart.convertFromPixel({ gridIndex: 0 }, [x, y]) as number[];
			if (index == null) return;
			return Math.max(0, Math.min(this.categoryTimestamps.length - 1, Math.round(index)));
		},
		onChartInit() {
			this.chartWidth = this.chart?.getWidth() ?? 0;
			// whole column is clickable, not only the bar itself
			this.chart?.getZr().on("click", (e: { offsetX: number; offsetY: number }) => {
				this.onChartTap(e.offsetX, e.offsetY);
			});
			// echarts lifts a highlighted element above its siblings, the svg renderer
			// then re-inserts every bar on each hover step. Nothing overlaps here, so
			// the order can stay
			this.chart?.on("finished", () => {
				const elements = this.chart?.getZr().storage.getDisplayList() ?? [];
				for (const el of elements) (el as { z2EmphasisLift?: number }).z2EmphasisLift = 0;
			});
		},
		onChartResize() {
			this.chartWidth = this.chart?.getWidth() ?? 0;
		},
		hideSelectionTip() {
			this.dismissTip?.abort();
			this.chart?.dispatchAction({ type: "hideTip" });
		},
		onChartTap(x: number, y: number) {
			if (this.selection) {
				const slot = this.slotAt(x, y, false);
				if (slot === undefined || !containsSlot(this.selection, slot)) {
					this.$emit("update:selection", null);
				} else if (pointerState().touch) {
					this.chart?.dispatchAction({ type: "showTip", x, y });
					this.dismissTip = new AbortController();
					const options = { signal: this.dismissTip.signal, capture: true };
					window.addEventListener("pointerdown", this.hideSelectionTip, options);
					window.addEventListener("scroll", this.hideSelectionTip, options);
				}
				return;
			}
			this.emitSlotAt(x, y);
			// a day has nothing to drill into, the click picks an entity instead
			const entity = this.period === PERIODS.DAY && this.entityAt(x, y);
			if (entity) this.onEntity?.(entity);
		},
		// a longer period opens the slot, a day the entity under the pointer
		clickableAt(x: number, y: number): boolean {
			if (this.period === PERIODS.DAY) return !!this.onEntity && !!this.entityAt(x, y);
			return this.series.length > 0 && this.inPlot([x, y]);
		},
		// the entity whose part of the stack is under the pointer
		entityAt(x: number, y: number): HistorySeries | undefined {
			const chart = this.chart;
			if (!chart || !this.stackEntities) return undefined;
			if (!chart.containPixel({ gridIndex: 0 }, [x, y])) return undefined;
			const [slot, at] = chart.convertFromPixel({ gridIndex: 0 }, [x, y]) as number[];
			const idx = Math.round(slot ?? -1);
			const bars = (this as unknown as WithChartOption).chartOption["series"] as {
				id?: string;
				data?: (number | null | { value: number })[];
			}[];
			// bars are silent for the slot highlight, so walk the stack by hand
			let up = 0;
			let down = 0;
			for (const bar of bars) {
				const m = /^entity-\d+-(\d+)-/.exec(bar.id ?? "");
				const item = bar.data?.[idx];
				const value = (typeof item === "object" ? item?.value : item) ?? 0;
				if (!m || !value || at === undefined) continue;
				const from = value > 0 ? up : down;
				if (value > 0) up += value;
				else down += value;
				if (at >= Math.min(from, from + value) && at <= Math.max(from, from + value))
					return this.series[Number(m[1])];
			}
			return undefined;
		},
		// inside the bars or the panel below them, both share the x axis
		inPlot(point: number[]): boolean {
			const grids = this.subPanel ? [0, 1] : [0];
			return grids.some((gridIndex) => !!this.chart?.containPixel({ gridIndex }, point));
		},
		emitSlotAt(x: number, y: number) {
			const chart = this.chart;
			if (!chart || !this.inPlot([x, y])) return;
			const [idx] = chart.convertFromPixel({ seriesIndex: 0 }, [x, y]);
			const start = this.categoryTimestamps[Math.round(idx ?? -1)];
			if (start !== undefined) this.$emit("slot", new Date(start));
		},
		applyChartOption() {
			// the element may have been laid out after init
			this.chartWidth = this.chart?.getWidth() ?? 0;
			const opt = (this as unknown as WithChartOption).chartOption;
			const focusChanged = this.previousFocusedEntity !== this.focusedEntity;
			const hoverChanged = this.previousHoveredEntity !== this.hoveredEntity;
			const periodChanged = this.previousPeriod !== this.period;
			// Fingerprint the set of series IDs in their render order so we can
			// detect when entities are added or removed (e.g. a filtered loadpoint
			// re-appears after navigating to a new day).
			const newSeriesKey = (opt["series"] as Array<{ id?: string }>)
				.map((s) => s.id ?? "")
				.join(",");
			// Full reset on period/composition change — replaceMerge re-appends
			// re-introduced series at the end and flips stack order. Otherwise
			// partial update lets stable IDs animate value transitions.
			const viewChanged = this.previousView !== this.viewKey;
			const fullReset =
				periodChanged || viewChanged || newSeriesKey !== this.previousSeriesKey;
			this.chart?.setOption(
				fullReset
					? { ...opt, animation: !viewChanged }
					: {
							animation: !focusChanged && !hoverChanged,
							xAxis: opt["xAxis"],
							yAxis: opt["yAxis"],
							series: opt["series"],
							tooltip: opt["tooltip"],
						},
				fullReset ? { notMerge: true } : { replaceMerge: ["series", "yAxis"] }
			);
			this.previousFocusedEntity = this.focusedEntity as number | null;
			this.previousHoveredEntity = this.hoveredEntity;
			this.previousPeriod = this.period as PERIODS;
			this.previousSeriesKey = newSeriesKey;
			this.previousView = this.viewKey;
		},
		onTouchTooltipReset() {
			this.clearHover();
		},
		// highlight the hovered slot. Manual, so slots without a bar are skipped and the panel's line gets its dot
		onChartMouseMove(e: { offsetX: number; offsetY: number }) {
			if (!this.chart) return;
			const point: [number, number] = [e.offsetX, e.offsetY];
			// zrender resets the cursor on every move
			if (this.selection) this.chart.getZr().setCursorStyle("crosshair");
			else if (this.clickableAt(e.offsetX, e.offsetY))
				this.chart.getZr().setCursorStyle("pointer");
			// a focused entity is alone already
			const entity =
				!this.selection &&
				this.focusedEntity === null &&
				this.series.length > 1 &&
				this.entityAt(e.offsetX, e.offsetY);
			this.hoveredEntity = entity
				? (entity.paletteIndex ?? this.series.indexOf(entity))
				: null;
			if (!this.inPlot(point)) {
				this.clearHighlight();
				return;
			}
			const grid = this.chart.convertFromPixel({ gridIndex: 0 }, point) as number[];
			const slot = Math.round(grid[0]!);
			if (containsSlot(this.selection, slot)) {
				this.clearHighlight();
				return;
			}
			if (slot === this.activeSlot) return;
			// in a slot without a bar only the lines get their dot
			const lines = [
				...(this.subPanel?.series.map((s) => s["id"]) ?? []),
				...(this.showOverlay ? ["overlay"] : []),
			];
			if (!this.slotsWithData[slot] && !lines.length) {
				this.clearHighlight();
				return;
			}
			this.activeSlot = slot;
			this.chart.dispatchAction({ type: "downplay" });
			this.chart.dispatchAction({
				type: "highlight",
				dataIndex: slot,
				...(this.slotsWithData[slot] ? {} : { seriesId: lines }),
			});
		},
		clearHover() {
			this.hoveredEntity = null;
			this.clearHighlight();
		},
		clearHighlight() {
			if (this.activeSlot === null) return;
			this.activeSlot = null;
			this.chart?.dispatchAction({ type: "downplay" });
		},
		timestampKey(t: number): string {
			// the slot's position in the day, wall clock times repeat on a daylight saving change
			if (this.period === PERIODS.DAY) {
				return `t${Math.floor((t - this.from.getTime()) / SLOT_MS)}`;
			}
			const { month, day } = dateParts(t);
			return this.period === PERIODS.YEAR ? `m${month}` : `d${day}`;
		},
		// an energy and returnEnergy pair in the order the bars stack, top first
		upperFirst<T>(pair: [T, T]): [T, T] {
			return this.mirrored ? [pair[1], pair[0]] : pair;
		},
		directionLabel(s: HistorySeries, dir: "energy" | "returnEnergy"): string {
			const key = `energy.direction.${s.group}.${dir}`;
			const label = this.$t(key);
			if (label === key) return s.title;
			if (this.series.length > 1) return `${s.title} ${label}`;
			return String(label);
		},
		singleEntityName(s: HistorySeries): string {
			if (this.series.length > 1) return s.title;
			if (s.group === "loadpoint") {
				return this.$t(s.isTemp ? "energy.flow.heating" : "energy.flow.charging");
			}
			const key = `energy.group.${s.group}`;
			const label = this.$t(key);
			return label === key ? s.title : String(label);
		},
	},
});
</script>

<style scoped>
.history-chart-wrapper {
	width: 100%;
}
.history-chart {
	width: 100%;
}
/* an axis label wider than the grid's inset grows out of the chart instead of being cut off */
.history-chart :deep(div),
.history-chart :deep(svg) {
	overflow: visible !important;
}
.selection-layer {
	position: absolute;
	pointer-events: none;
}
.selection-band {
	position: absolute;
	inset-block: 0;
	left: var(--start);
	width: var(--width);
	background-color: color-mix(in srgb, var(--evcc-default-text) 10%, transparent);
	border-inline: 1px solid color-mix(in srgb, var(--evcc-default-text) 50%, transparent);
}
.selection-label {
	--center: calc(var(--start) + var(--width) / 2);
	position: absolute;
	bottom: calc(100% + 4px);
	left: var(--center);
	transform: translateX(calc(-1 * var(--center)));
	pointer-events: auto;
	background: var(--evcc-default-text);
	color: var(--evcc-box);
	font-size: 0.8125rem;
	padding: 0.25rem 0.625rem;
	border-radius: 1rem;
	white-space: nowrap;
}
</style>
