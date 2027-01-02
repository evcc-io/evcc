<!--
	Layout and style changes here need manual visual confirmation in Storybook (Energyflow.stories),
	including thin-segment and label edge cases.
-->
<template>
	<div
		data-testid="visualization"
		class="visualization"
		:class="{ 'visualization--ready': transitionsEnabled }"
	>
		<div class="label-scale d-flex">
			<div class="d-flex justify-content-start flex-grow-1">
				<LabelBar v-bind="labelBarProps('top', 'pvProduction')">
					<shopicon-regular-sun></shopicon-regular-sun>
				</LabelBar>
				<LabelBar class="battery-label" v-bind="labelBarProps('top', 'batteryDischarge')">
					<BatteryIcon :soc="batterySoc" />
				</LabelBar>
				<LabelBar v-bind="labelBarProps('top', 'gridImport')">
					<shopicon-regular-powersupply></shopicon-regular-powersupply>
				</LabelBar>
				<LabelBar v-bind="labelBarProps('top', 'unknownImport')">
					<QuestionIcon />
				</LabelBar>
			</div>
			<!-- In/Out stay English: narrow column, translations would not fit -->
			<div class="label-scale-name">In</div>
		</div>
		<div ref="site_progress" class="site-progress">
			<div class="site-progress-bar self-pv" :style="{ width: widthTotal(selfPv) }">
				<AnimatedNumber
					v-if="selfPv && visualizationReady"
					class="power"
					:to="selfPv"
					:format="fmtBarValue"
				/>
			</div>
			<div class="site-progress-bar self-battery" :style="{ width: widthTotal(selfBattery) }">
				<AnimatedNumber
					v-if="selfBattery && visualizationReady"
					class="power"
					:to="selfBattery"
					:format="fmtBarValue"
				/>
			</div>
			<div class="site-progress-bar grid-import" :style="{ width: widthTotal(gridImport) }">
				<AnimatedNumber
					v-if="gridImport && visualizationReady"
					class="power"
					:to="gridImport"
					:format="fmtBarValue"
				/>
			</div>
			<div class="site-progress-bar pv-export" :style="{ width: widthTotal(pvExport) }">
				<AnimatedNumber
					v-if="pvExport && visualizationReady"
					class="power"
					:to="pvExport"
					:format="fmtBarValue"
				/>
			</div>
			<div
				class="site-progress-bar unknown-power"
				:style="{ width: widthTotal(unknownPower) }"
			>
				<AnimatedNumber
					v-if="unknownPower && visualizationReady"
					class="power"
					:to="unknownPower"
					:format="fmtBarValue"
				/>
			</div>
			<div v-if="total <= 0" class="site-progress-bar w-100 grid-import">
				<span>{{ fmtW(0, POWER_UNIT.AUTO, true) }}</span>
			</div>
		</div>
		<div class="label-scale d-flex">
			<div class="d-flex justify-content-start flex-grow-1">
				<LabelBar v-bind="labelBarProps('bottom', 'homePower')">
					<shopicon-regular-home></shopicon-regular-home>
				</LabelBar>
				<LabelBar
					v-for="(lp, index) in loadpoints"
					:key="index"
					v-bind="labelBarProps('bottom', 'loadpoints', lp.chargePower)"
				>
					<VehicleIcon :name="lp.icon" />
				</LabelBar>
				<LabelBar class="battery-label" v-bind="labelBarProps('bottom', 'batteryCharge')">
					<BatteryIcon :soc="batterySoc" :mode="batteryMode" />
				</LabelBar>
				<LabelBar v-bind="labelBarProps('bottom', 'pvExport')">
					<shopicon-regular-powersupply></shopicon-regular-powersupply>
				</LabelBar>
				<LabelBar v-bind="labelBarProps('bottom', 'unknownOutput')">
					<QuestionIcon />
				</LabelBar>
			</div>
			<div class="label-scale-name">Out</div>
		</div>
		<router-link
			v-if="batteryConfigured"
			to="/battery"
			class="battery-status"
			:class="{ 'battery-status--normal': batteryModeNormal }"
			:aria-label="$t('main.energyflow.batteryStatus')"
			@click.stop
		>
			<BatteryIcon :soc="batterySoc" :mode="batteryMode" />
		</router-link>
	</div>
</template>

<script lang="ts">
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import BatteryIcon from "./BatteryIcon.vue";
import LabelBar from "./LabelBar.vue";
import AnimatedNumber from "../Helper/AnimatedNumber.vue";
import VehicleIcon from "../VehicleIcon";
import QuestionIcon from "../MaterialIcon/Question.vue";
import "@h2d2/shopicons/es/regular/sun";
import "@h2d2/shopicons/es/regular/home";
import { defineComponent, type PropType } from "vue";
import { BATTERY_MODE, type UiLoadpoint } from "@/types/evcc";

export type EnergyflowLoadpoint = Pick<
	UiLoadpoint,
	| "id"
	| "icon"
	| "displayTitle"
	| "chargePower"
	| "charging"
	| "chargerFeatureHeating"
	| "vehicleSoc"
>;

type PowerLabel =
	| "pvProduction"
	| "batteryDischarge"
	| "gridImport"
	| "unknownImport"
	| "homePower"
	| "batteryCharge"
	| "pvExport"
	| "unknownOutput"
	| "loadpoints";

export default defineComponent({
	name: "Visualization",
	components: { BatteryIcon, LabelBar, AnimatedNumber, VehicleIcon, QuestionIcon },
	mixins: [formatter],
	props: {
		gridImport: { type: Number, default: 0 },
		selfPv: { type: Number, default: 0 },
		selfBattery: { type: Number, default: 0 },
		pvExport: { type: Number, default: 0 },
		loadpoints: { type: Array as PropType<EnergyflowLoadpoint[]>, default: () => [] },
		batterySoc: { type: Number },
		batteryCharge: { type: Number, default: 0 },
		batteryDischarge: { type: Number, default: 0 },
		batteryConfigured: { type: Boolean, default: false },
		batteryMode: { type: String as PropType<BATTERY_MODE> },
		pvProduction: { type: Number, default: 0 },
		homePower: { type: Number, default: 0 },
		powerUnit: { type: String as PropType<POWER_UNIT>, default: POWER_UNIT.KW },
		inPower: { type: Number, default: 0 },
		outPower: { type: Number, default: 0 },
	},
	data() {
		return { width: 0, transitionsEnabled: false };
	},
	computed: {
		total() {
			return this.gridImport + this.selfPv + this.selfBattery + this.pvExport;
		},
		unknownImport() {
			// input/output mismatch > 10%
			return this.applyThreshold(Math.max(0, this.outPower - this.inPower), 10);
		},
		unknownOutput() {
			// input/output mismatch > 10%
			return this.applyThreshold(Math.max(0, this.inPower - this.outPower), 10);
		},
		unknownPower() {
			if (this.unknownImport || this.unknownOutput) {
				const total = Math.max(this.inPower, this.outPower);
				return Math.abs(total - this.total);
			}
			return 0;
		},
		visualizationReady() {
			return this.total > 0 && this.width > 0;
		},
		batteryModeNormal() {
			return [undefined, BATTERY_MODE.NORMAL, BATTERY_MODE.UNKNOWN].includes(
				this.batteryMode
			);
		},
	},

	watch: {
		visualizationReady(newVal: boolean) {
			if (newVal && !this.transitionsEnabled) {
				// ensure screen is drawn before enabling transitions
				requestAnimationFrame(() => {
					requestAnimationFrame(() => {
						this.transitionsEnabled = true;
					});
				});
			}
		},
	},
	mounted() {
		this.$nextTick(function () {
			window.addEventListener("resize", this.updateElementWidth);
			this.updateElementWidth();
		});
	},
	beforeUnmount() {
		window.removeEventListener("resize", this.updateElementWidth);
	},
	methods: {
		widthTotal(power: number) {
			if (this.total === 0 || power === 0) return "0";
			return (100 / this.total) * power + "%";
		},
		fmtBarValue(watt: number) {
			if (!this.enoughSpaceForValue(watt)) {
				return "";
			}
			const withUnit = this.enoughSpaceForUnit(watt);
			return this.fmtW(watt, this.powerUnit, withUnit);
		},
		powerLabelAvailableSpace(power: number) {
			if (this.total === 0) return 0;
			const percent = (100 / this.total) * power;
			return (this.width / 100) * percent;
		},
		enoughSpaceForValue(power: number) {
			return this.powerLabelAvailableSpace(power) > 40;
		},
		enoughSpaceForUnit(power: number) {
			return this.powerLabelAvailableSpace(power) > 60;
		},
		applyThreshold(power: number, threshold = 2) {
			const percent = (100 / this.total) * power;
			return percent < threshold ? 0 : power;
		},
		updateElementWidth() {
			this.width = this.$refs["site_progress"]?.getBoundingClientRect().width ?? 0;
		},
		labelBarProps(position: string, name: PowerLabel, val?: number) {
			const value = val ?? (name === "loadpoints" ? 0 : this[name]);
			const space = this.powerLabelAvailableSpace(value);
			return {
				value,
				// shrink the icon to an anonymous dot when the bar gets narrow,
				// drop the dot once the bar is too thin to render it cleanly
				hideIcon: space < 40,
				hideDot: space < 16,
				style: { "flex-basis": this.widthTotal(value) },
				[position]: true,
			};
		},
	},
});
</script>
<style scoped>
.site-progress {
	--height: 2.5rem;
	height: var(--height);
	border-radius: 10px;
	display: flex;
	overflow: hidden;
	margin-right: 1.2rem;
	/* Safari composites the width-animated bars without subpixel antialiasing, blurring labels on 1x displays */
	-webkit-font-smoothing: antialiased;
}
.label-scale-name {
	color: var(--evcc-gray);
	flex-basis: 1.2rem;
	flex-grow: 0;
	flex-shrink: 0;
	writing-mode: tb-rl;
	line-height: 1;
	text-align: center;
}
.site-progress-bar {
	display: flex;
	justify-content: center;
	align-items: center;
	overflow: hidden;
	position: relative;
	width: 0;
}
.visualization--ready .site-progress-bar {
	transition-property: width;
	transition-duration: var(--evcc-transition-medium);
	transition-timing-function: linear;
}
.grid-import {
	background-color: var(--evcc-grid);
	color: var(--bs-white);
}
html.dark .grid-import {
	color: var(--bs-dark);
}

.self-pv {
	background-color: var(--evcc-pv);
	color: var(--bs-dark);
}
.self-battery {
	background-color: var(--evcc-battery);
	color: var(--bs-dark);
}
.pv-export {
	background-color: var(--evcc-export);
	color: var(--bs-dark);
}
.unknown-power {
	background-color: var(--evcc-gray);
	color: var(--bs-dark);
}
.power {
	display: block;
	margin: 0 0.2rem;
	white-space: nowrap;
	overflow: hidden;
}
.visualization--ready :deep(.label-bar) {
	transition-property: flex-basis, opacity;
	transition-duration: var(--evcc-transition-medium), var(--evcc-transition-fast);
	transition-timing-function: linear, ease;
}
.visualization--ready :deep(.label-bar-icon) {
	transition-duration: var(--evcc-transition-very-fast), 500ms;
}
.battery-status {
	position: absolute;
	top: 2.5rem;
	right: -0.25rem;
	color: var(--evcc-gray);
}
.visualization--ready .battery-status {
	transition-property: opacity, visibility;
	transition-duration: var(--evcc-transition-medium);
}
/* redundant while a battery label already shows its icon */
.visualization:has(.battery-label:not(.label-bar--hide-icon)) .battery-status--normal {
	opacity: 0;
	visibility: hidden;
}
</style>
