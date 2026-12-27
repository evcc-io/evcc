<template>
	<div
		ref="chartEl"
		class="pattern"
		:style="{ height: `${chartHeight}px` }"
		data-testid="pattern-chart"
	></div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import {
	boundaryAxis,
	boundarySeries,
	energyGrid,
	FONT_FAMILY,
	tooltipStyle,
	tooltipTable,
	weekBoundaries,
	xAxisLabelStyle,
} from "./echarts";
import echartsChart from "@/mixins/echartsChart";
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import colors, { setAlpha } from "@/colors";
import { slotWatts } from "./slots";
import { SLOT_MS } from "@/utils/time";
import { energyLabel } from "./groups";
import type { HistorySeries } from "./GroupChart.vue";
import { PERIODS } from "../Sessions/types";
import { labelStep, DAY_STEPS, MONTH_STEPS } from "@/utils/labelStep";
import { DAY_MS, dayKey, fromParts, fromKeys, dateParts } from "@/utils/time";
import { is12hFormat, weekStart } from "@/units";
import store from "@/store";
import { CURRENCY } from "@/types/evcc";
import { PANEL_EXTRA, panelGrids, socTempPanel, type SubPanel } from "./subPanel";

// energy of one entity as a pattern: a row of 15 minute cells for a day, hour by day for a month, day calendar for longer ranges
export default defineComponent({
	name: "PatternChart",
	mixins: [formatter, echartsChart],
	props: {
		series: { type: Object as PropType<HistorySeries>, required: true },
		color: { type: String, required: true },
		from: { type: Date, required: true },
		to: { type: Date, required: true },
		period: { type: String as PropType<PERIODS>, required: true },
		// names the energy in the day tooltip beside soc or temperature
		valueLabel: String,
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
		currencyMode: Boolean,
		// same as the bar chart so toggling does not jump
		height: { type: Number, default: 260 },
	},
	data() {
		return { chartWidth: 0 };
	},
	computed: {
		// 92 or 100 on a day with a daylight saving change
		daySlots(): number {
			return Math.round((this.to.getTime() - this.from.getTime()) / SLOT_MS);
		},
		// day: soc or temperature per slot
		socTempValues(): (number | null)[] | null {
			if (this.period !== PERIODS.DAY) return null;
			if (!this.series.data.some((slot) => slot.socTemp != null)) return null;
			const values: (number | null)[] = Array.from({ length: this.daySlots }, () => null);
			for (const slot of this.series.data) {
				values[this.slotIndex(slot.start)] = slot.socTemp ?? null;
			}
			return values;
		},
		// in its own panel below the row, like the bar chart
		subPanel(): SubPanel | null {
			if (!this.socTempValues) return null;
			const isTemp = !!this.series.isTemp;
			return socTempPanel(this.socTempValues, this.color, isTemp, (v) =>
				isTemp ? this.fmtNumber(v, 0, "celsius") : this.fmtPercentage(v)
			);
		},
		chartHeight(): number {
			return this.height + (this.subPanel ? PANEL_EXTRA : 0);
		},
		valueOf(): (slot: { energy: number; cost?: number }) => number | undefined {
			return (slot) => (this.currencyMode ? slot.cost : slot.energy);
		},
		values(): number[] {
			return this.series.data
				.map((slot) => this.valueOf(slot))
				.filter((v): v is number => v !== undefined);
		},
		min(): number {
			return this.currencyMode ? Math.min(0, ...this.values) : 0;
		},
		max(): number {
			const peak = Math.max(0, ...this.values);
			if (!this.currencyMode) return peak;
			return peak || Math.abs(this.min);
		},
		// calendar: the scale ends at a strong day (95th percentile), one extreme day
		// would wash out all others
		calendarMax(): number {
			const values = [...this.values].sort((a, b) => a - b);
			return values[Math.floor(0.95 * (values.length - 1))] || this.max;
		},
		fmtValue(): (v: number) => string {
			return (v) =>
				this.currencyMode ? this.fmtMoneyWithSymbol(v, this.currency) : this.fmtKWh(v);
		},
		chartOption(): Record<string, unknown> {
			return {
				animation: false,
				textStyle: { fontFamily: FONT_FAMILY },
				...this.periodOption,
			};
		},
		visualMap(): Record<string, unknown> {
			const diverging = this.currencyMode && this.min < 0;
			return {
				show: false,
				min: this.min,
				max: this.max || 1,
				inRange: {
					color: diverging
						? [colors.export || this.color, setAlpha(this.color, "18"), this.color]
						: [setAlpha(this.color, "18"), this.color],
				},
				// the legend gradient would otherwise blend the default gray into the light end
				outOfRange: { color: "transparent" },
			};
		},
		periodOption(): Record<string, unknown> {
			switch (this.period) {
				case PERIODS.DAY:
					return this.slotRowOption;
				case PERIODS.MONTH:
					return this.hourDayOption;
				default:
					return this.calendarOption;
			}
		},
		// day: one row of 15 minute cells over the bar chart's frame, color by energy,
		// with the color scale above
		slotRowOption(): Record<string, unknown> {
			const energy = new Map(
				this.series.data.flatMap((slot) => {
					const value = this.valueOf(slot);
					return value === undefined
						? []
						: [[this.slotIndex(slot.start), value] as const];
				})
			);
			const step = labelStep(24, this.chartWidth, DAY_STEPS, is12hFormat() ? 56 : 40);
			const maxLabel = this.currencyMode
				? this.fmtMoneyWithSymbol(this.max, this.currency)
				: this.fmtW(slotWatts(this.max), POWER_UNIT.AUTO);
			const minLabel = this.currencyMode
				? this.fmtMoneyWithSymbol(this.min, this.currency)
				: "0";
			const panel = this.subPanel;
			const isTemp = !!this.series.isTemp;
			// same frame as the bar chart so toggling does not jump
			const grid = energyGrid();
			const xAxis = {
				type: "category",
				data: Array.from({ length: this.daySlots }, (_, i) => i),
				axisLine: { show: false },
				axisTick: { show: false },
				axisLabel: {
					...xAxisLabelStyle(),
					interval: 0,
					// full hours in even steps, 00:00 skipped like the bar chart
					formatter: (_: string, i: number) => {
						const start = new Date(this.from.getTime() + i * SLOT_MS);
						const { hour, minute } = dateParts(start);
						if (minute !== 0 || hour === 0 || hour % step !== 0) return "";
						return this.hourShort(start);
					},
				},
			};
			return {
				// one pointer and tooltip across the row and the panel
				axisPointer: { link: [{ xAxisIndex: "all" }] },
				tooltip: {
					trigger: "axis",
					axisPointer: { type: "shadow", shadowStyle: { color: "transparent" } },
					...tooltipStyle(colors.text || ""),
					formatter: (params: { axisValue: string | number }[]) => {
						const i = Number(params[0]?.axisValue);
						const kWh = energy.get(i);
						const socTemps = this.socTempValues;
						const socTemp = socTemps?.[i] ?? null;
						if (kWh === undefined && socTemp === null) return "";
						const start = new Date(this.from.getTime() + i * SLOT_MS);
						const t = (key: string) => this.$t(key);
						const values = this.currencyMode
							? [this.fmtMoneyWithSymbol(kWh ?? 0, this.currency)]
							: [
									this.fmtKWh(kWh ?? 0),
									this.fmtW(slotWatts(kWh ?? 0), POWER_UNIT.AUTO),
								];
						const headers = this.currencyMode
							? [this.$t("energy.grid.amount")]
							: [
									this.valueLabel || energyLabel(t, this.series.group, isTemp),
									`ø ${t("energy.socTemp.power")}`,
								];
						if (socTemps) {
							headers.push(t(`energy.socTemp.${isTemp ? "temperature" : "soc"}`));
							values.push(
								socTemp === null
									? ""
									: isTemp
										? this.fmtTemperature(socTemp)
										: this.fmtPercentage(socTemp)
							);
						}
						return tooltipTable(
							this.fmtTimeSlot(start, SLOT_MS),
							[{ values }],
							headers
						);
					},
				},
				// the scale colors the row only, not the panel's line
				visualMap: { ...this.legend(maxLabel, minLabel), seriesIndex: 0 },
				grid: panel ? panelGrids(grid, panel.track) : grid,
				// with a panel the labels sit below it
				xAxis: panel
					? [
							{ ...xAxis, axisLabel: { show: false } },
							{ ...xAxis, gridIndex: 1 },
							panel.xAxis,
						]
					: xAxis,
				yAxis: [
					{ type: "category", data: [""], show: false },
					...(panel ? [panel.yAxis] : []),
				],
				series: [
					{
						type: "heatmap",
						data: [...energy].map(([i, v]) => [i, 0, v]),
						itemStyle: {
							borderWidth: 1,
							borderColor: colors.box || "",
							borderRadius: 2,
						},
						emphasis: { disabled: true },
					},
					...(panel?.series ?? []),
				],
			};
		},
		dayStep(): number {
			return labelStep(31, this.chartWidth, MONTH_STEPS);
		},
		// month: hour of day over day of month
		hourDayOption(): Record<string, unknown> {
			const days = Math.round((this.to.getTime() - this.from.getTime()) / DAY_MS);
			const data = this.series.data.flatMap((slot) => {
				const value = this.valueOf(slot);
				if (value === undefined) return [];
				const { day, hour } = dateParts(new Date(slot.start));
				return [[day - 1, hour, value]];
			});
			return {
				tooltip: {
					...tooltipStyle(colors.text || ""),
					formatter: (params: { value: [number, number, number] }) => {
						const { year, month } = dateParts(this.from);
						const d = fromParts(year, month, params.value[0] + 1);
						return tooltipTable(
							`${this.fmtDayMonth(d)} · ${String(params.value[1]).padStart(2, "0")}:00`,
							[{ values: [this.fmtValue(params.value[2])] }]
						);
					},
				},
				visualMap: this.legend(this.fmtValue(this.max), this.fmtValue(this.min)),
				// same frame and label styles as the bar chart
				grid: energyGrid(),
				xAxis: [
					{
						type: "category",
						data: Array.from({ length: days }, (_, i) => i + 1),
						axisLine: { show: false },
						axisTick: { show: false },
						// even steps like the bar chart instead of dropping overlapping labels
						axisLabel: {
							...xAxisLabelStyle(),
							hideOverlap: false,
							interval: this.dayStep - 1,
						},
					},
					boundaryAxis(days),
				],
				yAxis: {
					type: "category",
					position: "right",
					data: Array.from({ length: 24 }, (_, i) => i),
					inverse: true,
					axisLine: { show: false },
					axisTick: { show: false },
					axisLabel: {
						fontSize: 10,
						opacity: 0.75,
						color: colors.muted || "",
						interval: 5,
					},
				},
				series: [
					{
						type: "heatmap",
						data,
						itemStyle: {
							borderWidth: 1,
							borderColor: colors.box || "",
							borderRadius: 2,
						},
						emphasis: { disabled: true },
					},
					boundarySeries(weekBoundaries(this.from, days, store.state?.country)),
				],
			};
		},
		// year: github style calendar of days
		calendarOption(): Record<string, unknown> {
			const last = new Date(this.to.getTime() - 1);
			const days = new Map(
				this.series.data.flatMap((slot) => {
					const value = this.valueOf(slot);
					return value === undefined
						? []
						: [[dayKey(new Date(slot.start)), value] as const];
				})
			);
			const cap = this.calendarMax;
			// days above the scale keep its full color
			const data = [...days].map(([day, energy]) => [day, Math.min(energy, cap)]);
			const capLabel = this.fmtValue(cap);
			return {
				tooltip: {
					...tooltipStyle(colors.text || ""),
					formatter: (params: { value: [string, number] }) =>
						tooltipTable(this.fmtDayMonthYear(fromKeys(params.value[0])), [
							{ values: [this.fmtValue(days.get(params.value[0]) ?? 0)] },
						]),
				},
				// calendar data is [day, energy], the energy sits in dimension 1
				// the scale below the days, clear of the card's header
				visualMap: {
					...this.legend(
						cap < this.max ? `≥ ${capLabel}` : capLabel,
						this.fmtValue(this.min)
					),
					min: this.min,
					max: cap || 1,
					dimension: 1,
					top: undefined,
					bottom: 0,
					left: 28,
				},
				calendar: {
					left: 28,
					right: 4,
					top: 20,
					bottom: 28,
					range: [dayKey(this.from), dayKey(last)],
					cellSize: ["auto", "auto"],
					splitLine: { show: false },
					itemStyle: {
						color: "transparent",
						borderWidth: 2,
						borderColor: colors.box || "",
					},
					dayLabel: {
						firstDay: weekStart(store.state?.country),
						nameMap: this.dayNames,
						fontSize: 10,
						color: colors.muted || "",
						margin: 6,
					},
					monthLabel: {
						nameMap: this.monthNames,
						fontSize: 10,
						color: colors.muted || "",
						margin: 6,
					},
					yearLabel: { show: false },
				},
				series: [
					{
						type: "heatmap",
						coordinateSystem: "calendar",
						data,
						itemStyle: { borderRadius: 3 },
						emphasis: { disabled: true },
					},
				],
			};
		},
		// single letters when twelve short names would touch
		monthNames(): string[] {
			const narrow = this.chartWidth < 480;
			return Array.from({ length: 12 }, (_, i) =>
				this.fmtMonthByIndex(i, narrow ? "narrow" : "short")
			);
		},
		dayNames(): string[] {
			// echarts expects sunday first
			return [0, 1, 2, 3, 4, 5, 6].map((i) => this.fmtWeekdayByIndex(i, "narrow"));
		},
	},
	methods: {
		// the color scale top left in the frame's header space, starting at the plot edge.
		// In steps: a cell is read against it at a glance
		legend(maxLabel: string, minLabel = "0"): Record<string, unknown> {
			return {
				...this.visualMap,
				dimension: 2,
				show: true,
				hoverLink: false,
				orient: "horizontal",
				left: 36,
				// text on the same line as the axis name
				top: 8,
				padding: 0,
				type: "piecewise",
				splitNumber: 6,
				// a scale, not a filter
				selectedMode: false,
				itemWidth: 9,
				itemHeight: 9,
				itemGap: 2,
				itemSymbol: "roundRect",
				showLabel: false,
				// an en space keeps the labels further off than the blocks are from each other
				text: [`\u2002${maxLabel}`, `${minLabel}\u2002`],
				textStyle: { fontSize: 10, color: setAlpha(colors.muted, "bf") || "" },
			};
		},
		// elapsed slots, like the labels and the bar chart
		slotIndex(start: string): number {
			return Math.floor((new Date(start).getTime() - this.from.getTime()) / SLOT_MS);
		},
		onChartInit() {
			this.chartWidth = this.chart?.getWidth() ?? 0;
			this.chart?.on("updateAxisPointer", this.onAxisPointer as (e: unknown) => void);
		},
		// the panel's line sits on its own axis, out of the tooltip's reach: its dot follows the hovered slot by hand
		onAxisPointer(e: { axesInfo: { axisDim: string; axisIndex: number; value: number }[] }) {
			if (!this.subPanel) return;
			const slot = e.axesInfo.find((a) => a.axisDim === "x" && a.axisIndex === 0)?.value;
			this.chart?.dispatchAction({ type: "downplay", seriesId: "soctemp" });
			if (slot != null) {
				this.chart?.dispatchAction({
					type: "highlight",
					seriesId: "soctemp",
					dataIndex: slot,
				});
			}
		},
		onChartResize() {
			this.chartWidth = this.chart?.getWidth() ?? 0;
		},
		// the period options have different coordinate systems, replace instead of merge
		applyChartOption() {
			this.chart?.resize();
			this.chartWidth = this.chart?.getWidth() ?? 0;
			this.chart?.setOption(this.chartOption, { notMerge: true });
		},
	},
});
</script>

<style scoped>
.pattern {
	width: 100%;
}
</style>
