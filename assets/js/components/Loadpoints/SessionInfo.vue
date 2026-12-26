<template>
	<div ref="root" class="sessionInfo">
		<!--
			Every available stat gets a cell. The first `fitCount` are laid out as fixed columns,
			the others stay in the DOM but out of the flow (.measure). That way their natural
			width is known and they can move in as soon as there is room for them.
		-->
		<LabelAndValue
			v-for="(option, index) in options"
			:key="option.key"
			class="stat"
			:class="{ measure: index >= fitCount }"
			:label="option.label"
			:aria-hidden="index >= fitCount ? 'true' : undefined"
			:data-testid="index < fitCount ? 'sessionInfoFixed' : undefined"
			align="end"
		>
			<template #value>
				<div :class="{ 'd-none d-sm-block': option.valueSm !== undefined }">
					{{ option.value }}
				</div>
				<div v-if="option.valueSm !== undefined" class="d-block d-sm-none">
					{{ option.valueSm }}
				</div>
			</template>
		</LabelAndValue>
		<!-- everything that did not fit stays selectable -->
		<div v-if="dropdownOptions.length" class="dropdown-cell" :class="{ divider: fitCount > 0 }">
			<LabelAndValue class="d-block" align="end">
				<template #label>
					<CustomSelect
						inline
						class="align-top"
						:selected="selectedOption?.key"
						:options="selectOptions"
						data-testid="sessionInfoSelect"
						@change="selectOption($event.target.value)"
					>
						<div
							class="text-decoration-underline text-truncate-xs-only"
							data-testid="sessionInfoLabel"
						>
							{{ label }}
						</div>
					</CustomSelect>
				</template>
				<template #value>
					<div class="value" data-testid="sessionInfoValue" @click="nextSessionInfo">
						<div :class="{ 'd-none d-sm-block': showSm }">{{ value }}</div>
						<div v-if="showSm" class="d-block d-sm-none">{{ valueSm }}</div>
					</div>
				</template>
			</LabelAndValue>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import LabelAndValue from "../Helper/LabelAndValue.vue";
import CustomSelect from "../Helper/CustomSelect.vue";
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import { getLoadpointSessionInfo, setLoadpointSessionInfo } from "@/uiLoadpoints";
import { fitColumns } from "./sessionInfoFit";
import type {
	CURRENCY,
	PeriodStats,
	SelectOption,
	SessionInfoKey,
	SessionInfoPeriod,
	SessionInfoPeriodValue,
} from "@/types/evcc";

interface Option {
	key: SessionInfoKey;
	name: string; // dropdown entry
	label: string; // card label, names the period outside the dropdown
	value: string;
	valueSm?: string;
	group?: string;
	available: boolean;
}

type OptionExtras = Partial<Pick<Option, "valueSm" | "available">>;

export default defineComponent({
	name: "LoadpointSessionInfo",
	components: {
		LabelAndValue,
		CustomSelect,
	},
	mixins: [formatter],
	props: {
		id: String,
		sessionCo2PerKWh: { type: Number, default: 0 },
		sessionPricePerKWh: { type: Number, default: 0 },
		sessionPrice: { type: Number, default: 0 },
		currency: String as PropType<CURRENCY>,
		sessionSolarPercentage: { type: Number, default: 0 },
		chargeRemainingDurationInterpolated: { type: Number, default: 0 },
		chargeDurationInterpolated: Number,
		sessionEnergy: { type: Number, default: 0 },
		last24h: Object as PropType<PeriodStats>,
		last7d: Object as PropType<PeriodStats>,
		tariffCo2: Number,
		tariffGrid: Number,
		chargerFeatureIntegratedDevice: Boolean,
	},
	data() {
		return {
			selectedKey: this.id ? getLoadpointSessionInfo(this.id) : undefined,
			// how many stats are shown as fixed columns, the rest lives in the dropdown.
			// 0 is the classic single stat layout, also used until the first measurement.
			fitCount: 0,
			resizeObserver: null as ResizeObserver | null,
		};
	},
	computed: {
		sessionOptions(): Option[] {
			const group = this.$t("main.loadpoint.session");
			const option = (
				key: SessionInfoKey,
				value: string,
				{ valueSm, available = true }: OptionExtras = {}
			): Option => {
				const name = this.$t(`main.loadpoint.${key}`);
				return { key, name, label: name, value, valueSm, group, available };
			};
			const remaining = this.chargeRemainingDurationInterpolated > 0;
			const priced = this.tariffGrid !== undefined;
			const co2 = this.tariffCo2 !== undefined;
			return [
				option("remaining", this.fmtDuration(this.chargeRemainingDurationInterpolated), {
					available: remaining,
				}),
				option("finished", this.fmtHourMinute(this.finishTime), { available: remaining }),
				option("duration", this.fmtDuration(this.chargeDurationInterpolated)),
				option("solar", this.fmtPercentage(this.sessionSolarPercentage, 1)),
				option("avgPrice", this.fmtAvgPrice(this.sessionPricePerKWh), {
					valueSm: this.fmtAvgPriceShort(this.sessionPricePerKWh),
					available: priced,
				}),
				option("price", this.fmtMoneyWithSymbol(this.sessionPrice, this.currency), {
					available: priced,
				}),
				option("co2", this.fmtCo2Medium(this.sessionCo2PerKWh), {
					valueSm: this.fmtCo2Short(this.sessionCo2PerKWh),
					available: co2,
				}),
				option("emission", this.fmtEmission(this.sessionCo2PerKWh, this.sessionEnergy), {
					available: co2,
				}),
			];
		},
		periodOptions(): Option[] {
			return [
				...this.optionsForPeriod("last24h", this.last24h),
				...this.optionsForPeriod("last7d", this.last7d),
			];
		},
		options(): Option[] {
			const session = this.chargerFeatureIntegratedDevice ? [] : this.sessionOptions;
			return [...session, ...this.periodOptions].filter((option) => option.available);
		},
		// stats that did not fit next to each other, reachable via the dropdown
		dropdownOptions(): Option[] {
			return this.options.slice(this.fitCount);
		},
		optionKeys(): SessionInfoKey[] {
			return this.dropdownOptions.map((option) => option.key);
		},
		selectOptions(): SelectOption<SessionInfoKey>[] {
			return this.dropdownOptions.map(({ key, name, group }) => ({
				name,
				value: key,
				group,
			}));
		},
		// the remembered selection may be a fixed column right now, then the dropdown shows the first remaining stat
		selectedOption(): Option | undefined {
			return (
				this.dropdownOptions.find((option) => option.key === this.selectedKey) ||
				this.dropdownOptions[0]
			);
		},
		label() {
			return this.selectedOption?.label;
		},
		value() {
			return this.selectedOption?.value;
		},
		valueSm() {
			return this.selectedOption?.valueSm;
		},
		showSm() {
			return this.valueSm !== undefined;
		},
		finishTime() {
			const remainingSeconds = this.chargeRemainingDurationInterpolated;
			const now = new Date();
			if (remainingSeconds > 0) {
				return new Date(now.getTime() + remainingSeconds * 1000);
			}
			return now;
		},
	},
	watch: {
		// values change while charging (e.g. the running duration) and widths follow
		options() {
			this.$nextTick(() => this.fit());
		},
	},
	mounted() {
		this.fit();
		if (typeof ResizeObserver !== "undefined") {
			this.resizeObserver = new ResizeObserver(() => this.fit());
			this.resizeObserver.observe(this.$refs["root"] as HTMLElement);
		} else {
			window.addEventListener("resize", this.fit);
		}
		// web fonts change text widths after the first render
		document.fonts?.ready.then(() => this.fit());
	},
	beforeUnmount() {
		this.resizeObserver?.disconnect();
		window.removeEventListener("resize", this.fit);
	},
	methods: {
		// measure the natural width of every stat and let as many as possible move into the row
		fit() {
			const root = this.$refs["root"] as HTMLElement | undefined;
			if (!root) return;
			const cells = root.querySelectorAll<HTMLElement>(":scope > .stat");
			// layout width, a bounding rect would be too small on scaled down carousel slides
			const widths = Array.from(
				cells,
				(cell) => parseFloat(getComputedStyle(cell).width) || 0
			);
			const gap = parseFloat(getComputedStyle(root).columnGap) || 0;
			this.fitCount = fitColumns(widths, root.clientWidth, gap);
		},
		optionsForPeriod(prefix: SessionInfoPeriod, stats?: PeriodStats): Option[] {
			const group = this.$t(`main.loadpoint.${prefix}Energy`);
			const short = this.$t(`main.loadpoint.${prefix}Short`);
			const option = (
				suffix: SessionInfoPeriodValue,
				labelKey: string,
				value: string,
				{ valueSm, available = true }: OptionExtras = {}
			): Option => {
				const name = this.$t(`main.loadpoint.${labelKey}`);
				return {
					key: `${prefix}${suffix}` as SessionInfoKey,
					name,
					label: `${name} (${short})`,
					value,
					valueSm,
					group,
					available,
				};
			};
			// device cards say charged for vehicles and consumed for heaters
			const energyKey = this.chargerFeatureIntegratedDevice ? "consumed" : "charged";
			const { energy = 0, pvEnergy = 0, batteryEnergy = 0, pricePerKWh, price } = stats ?? {};
			// TODO clarify naming: solar includes the battery, like the session
			const solar = energy > 0 ? (100 * (pvEnergy + batteryEnergy)) / energy : 0;
			const priced = this.tariffGrid !== undefined;
			return [
				option("Energy", energyKey, this.fmtWh(energy, POWER_UNIT.AUTO)),
				option("Solar", "solar", this.fmtPercentage(solar, 1)),
				option("AvgPrice", "avgPrice", this.fmtAvgPrice(pricePerKWh ?? 0), {
					valueSm: this.fmtAvgPriceShort(pricePerKWh ?? 0),
					available: priced,
				}),
				option("Price", "price", this.fmtMoneyWithSymbol(price ?? 0, this.currency), {
					available: priced,
				}),
			];
		},
		fmtAvgPrice(value: number) {
			return this.fmtPricePerKWh(value, this.currency, false);
		},
		fmtAvgPriceShort(value: number) {
			return this.fmtPricePerKWh(value, this.currency, true);
		},
		fmtEmission(co2PerKWh: number, energyWh: number) {
			return this.fmtGrams((co2PerKWh * energyWh) / 1000);
		},
		nextSessionInfo() {
			// start from the stat the dropdown shows, the remembered one may be a fixed column
			const current = this.selectedOption?.key;
			const index = current ? this.optionKeys.indexOf(current) : -1;
			this.selectedKey = this.optionKeys[index + 1] || this.optionKeys[0];
			this.presist();
		},
		selectOption(value: SessionInfoKey) {
			this.selectedKey = value;
			this.presist();
		},
		presist() {
			if (this.selectedKey && this.id) {
				setLoadpointSessionInfo(this.id, this.selectedKey);
			}
		},
	},
});
</script>

<style scoped>
.sessionInfo {
	/* anchor for the measuring cells */
	position: relative;
	display: flex;
	justify-content: flex-end;
	align-items: flex-start;
	column-gap: 1.5rem;
	text-align: right;
}
.sessionInfo * {
	user-select: none;
	-webkit-user-select: none;
}
.sessionInfo .value {
	cursor: pointer;
}
.stat {
	flex: 0 0 auto;
	white-space: nowrap;
	/* keeps the width stable while the duration ticks, columns would come and go otherwise */
	font-variant-numeric: tabular-nums;
}
/* not shown, but laid out so we know how wide the stat would be */
.measure {
	position: absolute;
	top: 0;
	right: 0;
	width: max-content;
	visibility: hidden;
	pointer-events: none;
}
/* separator between the fixed columns and the dropdown, sits in the middle of the gap */
.dropdown-cell {
	position: relative;
	/* not a .stat: it is the only cell that is not guaranteed to fit, so it shrinks and wraps */
	flex: 0 1 auto;
	min-width: 0;
}
/* on its own it uses the full width, so the whole cell is a tap target */
.dropdown-cell:not(.divider) {
	flex-grow: 1;
}
.dropdown-cell.divider::before {
	content: "";
	position: absolute;
	top: 0.25rem;
	bottom: 1rem;
	left: -0.75rem;
	border-left: 1px solid var(--evcc-gray);
	opacity: 0.4;
}
</style>
