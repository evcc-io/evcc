<template>
	<span class="battery-fill" role="img" :aria-label="ariaLabel">
		<svg class="svg" viewBox="0 0 44 108" aria-hidden="true">
			<rect class="nub" x="15" y="1.5" width="14" height="7" rx="2" />
			<rect class="body" x="3" y="8" width="38" height="97" rx="6" />
			<defs>
				<clipPath :id="clipId">
					<rect
						:x="INNER_X"
						:y="INNER_Y"
						:width="INNER_W"
						:height="INNER_H"
						:rx="INNER_RADIUS"
					/>
				</clipPath>
				<clipPath :id="topClipId">
					<rect
						class="fill-clip"
						:x="INNER_X"
						:y="INNER_BOTTOM - fillHeight"
						:width="INNER_W"
						:height="topHeight"
					/>
				</clipPath>
			</defs>
			<g :clip-path="`url(#${clipId})`">
				<rect
					v-if="gridHeight > 0 && pvHeight > 0"
					class="grid-fill"
					:x="INNER_X"
					:y="INNER_BOTTOM - gridHeight"
					:width="INNER_W"
					:height="gridHeight"
				/>
				<g v-if="topHeight > 0" :clip-path="`url(#${topClipId})`">
					<rect
						:class="topFillClass"
						:x="INNER_X"
						:y="INNER_BOTTOM - fillHeight"
						:width="INNER_W"
						:height="topHeight + INNER_RADIUS"
						:rx="INNER_RADIUS"
					/>
				</g>
			</g>
		</svg>
		<span class="status-icon">
			<BatteryCharge
				:size="ICON_SIZE.M"
				class="layer grid-icon"
				:class="{ 'layer--active': mode === BATTERY_MODE.CHARGE }"
			/>
			<BatteryDischarge
				:size="ICON_SIZE.M"
				class="layer grid-icon"
				:class="{ 'layer--active': mode === BATTERY_MODE.DISCHARGE }"
			/>
			<ArrowDown
				:size="ICON_SIZE.M"
				class="layer"
				:class="{ 'layer--active': isCharging || isDischarging }"
				:style="{ '--rotate': arrowRotate }"
			/>
			<BatteryHoldDischarge
				:size="ICON_SIZE.M"
				class="layer"
				:class="{ 'layer--active': mode === BATTERY_MODE.HOLDDISCHARGE }"
			/>
			<BatteryHoldCharge
				:size="ICON_SIZE.M"
				class="layer"
				:class="{ 'layer--active': mode === BATTERY_MODE.HOLDCHARGE }"
			/>
			<Dot :size="ICON_SIZE.S" class="layer" :class="{ 'layer--active': isIdle }" />
		</span>
	</span>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import formatter from "@/mixins/formatter";
import { BATTERY_MODE, ICON_SIZE } from "@/types/evcc";
import ArrowDown from "../MaterialIcon/ArrowDown.vue";
import BatteryHoldDischarge from "../MaterialIcon/BatteryHoldDischarge.vue";
import BatteryHoldCharge from "../MaterialIcon/BatteryHoldCharge.vue";
import BatteryCharge from "../MaterialIcon/BatteryCharge.vue";
import BatteryDischarge from "../MaterialIcon/BatteryDischarge.vue";
import Dot from "../MaterialIcon/Dot.vue";
import { fillLevels } from "./batteryFill";

const INNER_X = 8;
const INNER_Y = 14;
const INNER_W = 28;
const INNER_H = 86;
const INNER_BOTTOM = INNER_Y + INNER_H;
const INNER_RADIUS = 3;

const LOCKED_MODES: BATTERY_MODE[] = [
	BATTERY_MODE.HOLDDISCHARGE,
	BATTERY_MODE.HOLDCHARGE,
	BATTERY_MODE.CHARGE,
	BATTERY_MODE.DISCHARGE,
];

let nextClipId = 0;

export default defineComponent({
	name: "BatteryFill",
	components: {
		ArrowDown,
		BatteryHoldDischarge,
		BatteryHoldCharge,
		BatteryCharge,
		BatteryDischarge,
		Dot,
	},
	mixins: [formatter],
	props: {
		soc: { type: Number, default: 0 },
		pvShare: Number,
		power: { type: Number, default: 0 }, // W, + discharging / - charging
		mode: String as PropType<BATTERY_MODE>,
	},
	data() {
		return {
			ICON_SIZE,
			BATTERY_MODE,
			INNER_X,
			INNER_Y,
			INNER_W,
			INNER_H,
			INNER_BOTTOM,
			INNER_RADIUS,
			clipId: `battery-fill-${++nextClipId}`,
			topClipId: `battery-fill-top-${nextClipId}`,
		};
	},
	computed: {
		levels() {
			return fillLevels(this.soc, this.pvShare);
		},
		fillHeight(): number {
			return INNER_H * this.levels.fill;
		},
		gridHeight(): number {
			return INNER_H * this.levels.grid;
		},
		pvHeight(): number {
			return INNER_H * this.levels.pv;
		},
		topHeight(): number {
			return this.pvHeight > 0 ? this.pvHeight : this.gridHeight;
		},
		topFillClass(): string | Record<string, boolean> {
			if (this.pvHeight <= 0) return "grid-fill";
			return { "pv-fill": true, "solid-fill": !this.levels.mix };
		},
		isLocked(): boolean {
			return LOCKED_MODES.includes(this.mode as BATTERY_MODE);
		},
		isCharging(): boolean {
			return !this.isLocked && this.power < -50;
		},
		isDischarging(): boolean {
			return !this.isLocked && this.power > 50;
		},
		isIdle(): boolean {
			return !this.isLocked && !this.isCharging && !this.isDischarging;
		},
		arrowRotate(): string {
			if (this.isCharging) return "180deg";
			if (this.isDischarging) return "0deg";
			return "90deg";
		},
		ariaLabel(): string {
			const soc = this.fmtPercentage(this.soc);
			if (!this.levels.mix) {
				return this.$t("battery.card.fillSoc", { soc });
			}
			return this.$t("battery.card.fillMix", {
				soc,
				pvShare: this.fmtPercentage((this.pvShare ?? 0) * 100),
				gridShare: this.fmtPercentage((1 - (this.pvShare ?? 0)) * 100),
			});
		},
	},
});
</script>

<style scoped>
.battery-fill {
	position: relative;
	display: flex;
	align-items: stretch;
	justify-content: center;
	width: 2.75rem;
	min-height: 5.75rem;
	height: 100%;
	flex-shrink: 0;
}
.svg {
	width: 100%;
	height: 100%;
	display: block;
}
.nub,
.body {
	fill: none;
	stroke: var(--bs-border-color);
	stroke-width: 2.5;
}
.nub {
	fill: var(--bs-border-color);
	stroke: none;
}
.grid-fill {
	fill: var(--evcc-grid);
}
.pv-fill {
	fill: var(--evcc-pv);
}
.grid-fill,
.pv-fill,
.fill-clip {
	transition:
		y var(--evcc-transition-medium) ease,
		height var(--evcc-transition-medium) ease;
}
.solid-fill {
	fill: var(--evcc-battery);
}
.status-icon {
	position: absolute;
	inset: 0;
	display: grid;
	place-items: center;
	color: var(--bs-body-color);
	pointer-events: none;
}
.layer {
	grid-area: 1 / 1;
	opacity: 0;
	--rotate: 0deg;
	--scale: 1;
	transform: scale(calc(var(--scale) * 0.5)) rotate(var(--rotate));
	transition:
		opacity var(--evcc-transition-medium) ease,
		transform var(--evcc-transition-medium) ease;
}
.layer :deep(path),
.layer :deep(circle) {
	stroke: var(--bs-white);
	stroke-width: 1.75;
	stroke-linejoin: round;
	stroke-linecap: round;
	paint-order: stroke fill;
}
.layer :deep(circle) {
	stroke-width: 1;
}
.layer--active {
	opacity: 1;
	transform: scale(var(--scale)) rotate(var(--rotate));
}
.grid-icon {
	--scale: 0.75;
}
</style>
