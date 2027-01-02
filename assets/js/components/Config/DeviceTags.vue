<template>
	<div v-if="tags">
		<div class="tags">
			<span
				v-for="(entry, index) in regularEntries"
				:key="index"
				:data-testid="`device-tag-${entry.name}`"
				class="d-flex gap-2 overflow-hidden text-truncate"
			>
				<div class="label overflow-hidden text-truncate flex-shrink-1 flex-grow-1">
					{{ deviceValueLabel(entry.name) }}
				</div>
				<div class="value" :class="[valueClasses(entry), truncateClasses(entry)]">
					{{ fmtDeviceValue(entry) }}
				</div>
			</span>
			<table v-if="hasPhaseEntries" class="table table-borderless table-sm my-0">
				<thead>
					<tr>
						<th></th>
						<th class="small evcc-gray text-end ps-2">L1</th>
						<th class="small evcc-gray text-end ps-2">L2</th>
						<th class="small evcc-gray text-end ps-2">L3</th>
						<th></th>
					</tr>
				</thead>
				<tbody>
					<tr
						v-for="(entry, index) in phaseEntries"
						:key="index"
						:data-testid="`device-tag-${entry.name}`"
					>
						<td class="text-truncate">
							{{ deviceValueLabel(entry.name) }}
						</td>
						<td
							v-for="(val, idx) in entry.value"
							:key="idx"
							class="value text-end tabular ps-2"
							:class="valueClasses(entry)"
						>
							{{ fmtPhaseValue(entry.name, val) }}
						</td>
						<td class="value unit-col ps-1" :class="valueClasses(entry)">
							{{ getPhaseUnit(entry.name) }}
						</td>
					</tr>
				</tbody>
			</table>
		</div>
		<div v-if="ratesSlots.length" class="forecast-section mt-2">
			<div class="d-flex justify-content-between mb-2">
				<div class="label">{{ $t("config.deviceValue.forecast") }}</div>
				<div class="text-end">
					<div v-if="activeSlot" class="value text-primary">
						{{ activeSlotCost }}
					</div>
					<div v-else class="value text-primary">
						{{ fmtRatesCostRange }}
					</div>
				</div>
			</div>
			<div class="forecast-chart-container">
				<TariffChart :slots="ratesSlots" @slot-hovered="slotHovered" />
			</div>
		</div>
	</div>
</template>
<script>
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import TariffChart from "../Tariff/TariffChart.vue";
import { generateRateSlots, calculateCostRange } from "@/utils/tariffSlots";
import { distanceValue, distanceUnit } from "@/units";

const HIDDEN_TAGS = ["icon", "heating", "integratedDevice", "continuous", "demandPredictor"];

const PHASE_TAGS = ["phaseCurrents", "phaseVoltages", "phasePowers"];

const FORECAST_TAGS = ["priceRates", "co2Rates", "solarRates", "temperatureRates"];

// display order, remaining tags follow in backend order
const FIRST_TAGS = ["power", "soc", "capacity", "energy", "returnEnergy", "chargeStatus"];

export default {
	name: "DeviceTags",
	components: { TariffChart },
	mixins: [formatter],
	props: {
		tags: Object,
		currency: String,
		usage: String,
	},
	data() {
		return {
			activeIndex: null,
		};
	},
	computed: {
		effectiveUsage() {
			return this.tags?.heating?.value ? "consumer" : this.usage;
		},
		regularEntries() {
			const entries = Object.entries(this.tags)
				.filter(
					([name]) =>
						!HIDDEN_TAGS.includes(name) &&
						!PHASE_TAGS.includes(name) &&
						!FORECAST_TAGS.includes(name)
				)
				.map(([name, { value, error, warning, muted, asleep }]) => {
					return { name, value, error, warning, muted, asleep };
				});
			const first = FIRST_TAGS.flatMap((name) =>
				entries.filter((entry) => entry.name === name)
			);
			const rest = entries.filter(({ name }) => !FIRST_TAGS.includes(name));
			return [...first, ...rest];
		},
		phaseEntries() {
			return Object.entries(this.tags)
				.filter(([name]) => PHASE_TAGS.includes(name))
				.sort(([a], [b]) => a.localeCompare(b))
				.map(([name, { value, error, warning, muted, asleep }]) => {
					return { name, value, error, warning, muted, asleep };
				});
		},
		hasPhaseEntries() {
			return this.phaseEntries.length > 0;
		},
		ratesEntry() {
			if (!this.tags) return null;

			const typeMap = {
				priceRates: "price",
				co2Rates: "co2",
				solarRates: "solar",
				temperatureRates: "temperature",
			};

			// Find which forecast tag is present
			for (const tagName of FORECAST_TAGS) {
				if (this.tags[tagName]) {
					const { value, error } = this.tags[tagName];
					return { name: tagName, type: typeMap[tagName], value, error };
				}
			}

			return null;
		},
		rates() {
			if (!this.ratesEntry?.value?.length) return [];
			return this.ratesEntry.value.map((rate) => ({
				start: new Date(rate.start),
				end: new Date(rate.end),
				value: rate.value,
			}));
		},
		ratesSlots() {
			return generateRateSlots(this.rates, this.weekdayShort);
		},
		activeSlot() {
			return this.activeIndex !== null ? this.ratesSlots[this.activeIndex] || null : null;
		},
		activeSlotCost() {
			const value = this.activeSlot?.value;
			if (value === undefined) {
				return "–";
			}
			return this.formatRateValue(value, true);
		},
		fmtRatesCostRange() {
			const slots = this.ratesSlots.filter((s) => s.value !== undefined);
			if (slots.length === 0) return "";

			const { min, max } = calculateCostRange(slots);

			if (min === undefined || max === undefined) return "";
			const fmtMax = this.formatRateValue(max, true);

			// For solar rates, show only max value
			if (this.ratesEntry?.type === "solar") {
				return `${this.$t("config.deviceValue.max")} ${fmtMax}`;
			}

			if (this.ratesEntry?.type === "price") {
				return this.fmtPriceRange(min, max, this.currency, true);
			}
			const fmtMin = this.formatRateValue(min, true);
			return `${fmtMin} – ${fmtMax}`;
		},
	},
	methods: {
		deviceValueLabel(name) {
			// same priority as the loadpoint status: continuous > heating > default
			const usages = [this.tags?.continuous?.value && "continuous", this.effectiveUsage];
			for (const usage of usages.filter(Boolean)) {
				const key = `config.deviceValue.usage.${usage}.${name}`;
				if (this.$te(key)) return this.$t(key);
			}
			return this.$t(`config.deviceValue.${name}`);
		},
		truncateClasses(entry) {
			// don't truncate numeric values
			return typeof entry.value === "string"
				? "overflow-hidden text-truncate"
				: "text-nowrap flex-shrink-0";
		},
		valueClasses(entry) {
			if (entry.asleep) {
				return "value--muted";
			}
			if (entry.error) {
				return "value--error";
			}
			if (entry.warning) {
				return "value--warning";
			}
			if (entry.muted || entry.value === null || entry.value === undefined) {
				return "value--muted";
			}
			return "";
		},
		fmtDeviceValue(entry) {
			const { name, value } = entry;
			if (entry.asleep) {
				return this.$t("config.deviceValue.asleep");
			}
			if (value === null || value === undefined) {
				return "";
			}
			switch (name) {
				case "power":
				case "maxPower":
				case "maxACPower":
				case "maxChargePower":
				case "maxDischargePower":
				case "demandPower":
				case "peakPower":
				case "solarForecast":
				case "dimLimit":
				case "curtailLimit":
				case "exportLimit":
				case "peakLimit":
					return this.fmtW(value, POWER_UNIT.AUTO);
				case "energy":
				case "returnEnergy":
				case "capacity":
				case "chargedEnergy":
					return this.fmtWh(value * 1e3, POWER_UNIT.AUTO);
				case "soc":
				case "vehicleLimitSoc":
					return this.fmtPercentage(value, 1);
				case "temp":
				case "heaterTempLimit":
				case "outdoorTemp":
					return this.fmtTemperature(value);
				case "odometer":
				case "range":
					return `${this.fmtNumber(distanceValue(value), 0)} ${distanceUnit()}`;
				case "chargeStatus": {
					// like the loadpoint status: continuous devices may run without being enabled
					const enabled = this.tags.enabled?.value;
					const status =
						value === "C" && this.tags.continuous?.value && !enabled ? "B" : value;
					return status ? this.deviceValueLabel(`chargeStatus${status}`) : "-";
				}
				case "status":
					// device without live instance
					return value === "disabled"
						? this.$t("config.general.disabled")
						: this.$t("config.deviceValue.notRunning");
				case "switchDevice":
					// switch device means no current control
					return this.$t(`config.deviceValue.${value ? "no" : "yes"}`);
				case "price":
				case "gridPrice":
				case "feedinPrice":
					return this.fmtPricePerKWh(value, this.currency, true);
				case "co2":
					return this.fmtCo2Short(value);
				case "powerRange":
					return `${this.fmtW(value[0])} / ${this.fmtW(value[1])}`;
				case "currentRange":
					return `${this.fmtNumber(value[0], 1)} A / ${this.fmtNumber(value[1], 1)} A`;
				case "current":
				case "maxCurrent":
					return `${this.fmtNumber(value, 1)} A`;
				case "curtailed":
					// devices report the allowed feed-in percent, the hems a plain flag
					return typeof value === "number"
						? this.fmtPercentage(value, 0)
						: this.$t(`config.deviceValue.${value ? "yes" : "no"}`);
				case "controllable":
				case "curtailable":
				case "phases1p3p":
				case "singlePhase":
				case "enabled":
				case "configured":
				case "connected":
				case "dimmed":
				case "loginBlocked":
				case "remoteEnabled":
					return value
						? this.$t("config.deviceValue.yes")
						: this.$t("config.deviceValue.no");
			}
			return value;
		},
		fmtPhaseValue(name, value) {
			if (value === null || value === undefined) {
				return "–";
			}
			switch (name) {
				case "phaseCurrents":
					return this.fmtNumber(value, 1);
				case "phaseVoltages":
					return this.fmtNumber(value, 0);
				case "phasePowers":
					return this.fmtW(value, POWER_UNIT.KW, false);
			}
			return value;
		},
		getPhaseUnit(name) {
			switch (name) {
				case "phaseCurrents":
					return "A";
				case "phaseVoltages":
					return "V";
				case "phasePowers":
					return "kW";
			}
			return "";
		},
		formatRateValue(value, short = false) {
			const type = this.ratesEntry?.type;
			switch (type) {
				case "price":
					return this.fmtPricePerKWh(value, this.currency, short);
				case "co2":
					return short ? this.fmtCo2Short(value) : this.fmtCo2Medium(value);
				case "solar":
					return this.fmtW(value);
				case "temperature":
					return this.fmtTemperature(value);
				default:
					return value;
			}
		},
		slotHovered(index) {
			this.activeIndex = index;
		},
	},
};
</script>
<style scoped>
.tags {
	display: grid;
	grid-template-columns: 1fr;
	grid-gap: 0.5rem;
}
.label {
	min-width: 4rem;
}
.value {
	font-weight: bold;
	color: var(--bs-primary);
}
.value:empty::after {
	color: var(--evcc-gray);
	content: "–";
}
.value--error {
	color: var(--bs-danger);
}
.value--warning {
	color: var(--bs-warning);
}
.value--muted {
	color: var(--evcc-gray) !important;
}
table th,
table td {
	padding: 0 0 0.5rem 0;
	white-space: nowrap;
}
.unit-col {
	width: 0.1%;
}
.forecast-chart-container {
	overflow-x: auto;
	overflow-y: hidden;
}
</style>
