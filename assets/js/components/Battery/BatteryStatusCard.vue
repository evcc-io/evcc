<template>
	<Card data-testid="battery-status-card">
		<div class="values">
			<LabelAndValue :label="title" :color="color" align="start">
				<h3 class="value m-0 fw-bold d-flex align-items-center gap-2" :style="{ color }">
					<SocGauge
						:soc="soc"
						:color="color"
						:power="power"
						:mode="controllable ? batteryMode : undefined"
					/>
					{{ fmtPercentage(soc) }}
				</h3>
			</LabelAndValue>

			<LabelAndValue
				class="text-center"
				:label="$t('battery.card.energy')"
				:value="energyKWh"
				:valueFmt="energyFmt"
				:extraValue="energySub"
				align="center"
			>
				<template v-if="!hasCapacity" #default>
					<div class="text-warning">{{ $t("battery.card.capacityMissing") }}</div>
					<router-link v-if="configRoute" :to="configRoute" class="small">
						{{ $t("battery.card.configure") }}
					</router-link>
				</template>
			</LabelAndValue>

			<LabelAndValue
				class="text-end"
				:label="$t('battery.card.power')"
				:value="powerValue"
				:extraValue="powerState"
				align="end"
			/>
		</div>

		<div v-if="hasPrice || hasCo2" class="values mt-3 pt-3 border-top">
			<LabelAndValue
				v-if="hasPrice"
				:label="$t('battery.card.price')"
				:value="priceValue"
				align="start"
			/>
			<LabelAndValue
				v-if="hasCo2"
				:class="hasPrice ? 'text-center' : 'text-start'"
				:label="$t('battery.card.co2')"
				:value="co2Value"
				:align="hasPrice ? 'center' : 'start'"
			/>
		</div>

		<OptimizerInfo
			v-if="suggestion || forecast?.highest || forecast?.lowest"
			class="mt-3 pt-3 border-top"
			:suggestion="suggestion"
			:forecast="forecast"
		/>
	</Card>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { buildQuery } from "@/configModal";
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import Card from "../Helper/Card.vue";
import LabelAndValue from "../Helper/LabelAndValue.vue";
import SocGauge from "./SocGauge.vue";
import OptimizerInfo from "./OptimizerInfo.vue";
import { BATTERY_MODE, CURRENCY, type BatteryForecast, type BatterySuggestion } from "@/types/evcc";

export default defineComponent({
	name: "BatteryStatusCard",
	components: { Card, LabelAndValue, SocGauge, OptimizerInfo },
	mixins: [formatter],
	inheritAttrs: false,
	props: {
		title: { type: String, default: "" },
		id: Number,
		soc: { type: Number, default: 0 },
		power: { type: Number, default: 0 }, // W, + discharging / - charging
		capacity: { type: Number, default: 0 }, // kWh, 0 = unspecified
		color: { type: String, default: "" },
		controllable: { type: Boolean, default: false },
		batteryMode: String as PropType<BATTERY_MODE>,
		suggestion: { type: Object as PropType<BatterySuggestion | null>, default: null },
		forecast: { type: Object as PropType<BatteryForecast | null>, default: null },
		price: Number, // per kWh of the stored energy
		co2: Number, // g/kWh of the stored energy
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
	},
	computed: {
		hasCapacity(): boolean {
			return this.capacity > 0;
		},
		configRoute(): RouteLocationRaw | null {
			if (!this.id) {
				return null;
			}
			const entry = { name: "meter", type: "battery", id: this.id, focus: "capacity" };
			return { path: "/config", query: buildQuery([entry]), hash: "#pv-battery" };
		},
		energyKWh(): number {
			return (this.soc / 100) * this.capacity;
		},
		energyFmt(): (n: number) => string {
			return (n: number) => this.fmtWh(n * 1e3, POWER_UNIT.KW, true, 1);
		},
		energySub(): string {
			return this.$t("battery.card.ofTotal", {
				total: this.fmtWh(this.capacity * 1e3, POWER_UNIT.KW, true, 1),
			});
		},
		hasPrice(): boolean {
			return typeof this.price === "number";
		},
		hasCo2(): boolean {
			return typeof this.co2 === "number";
		},
		priceValue(): string {
			return this.fmtPricePerKWh(this.price ?? 0, this.currency);
		},
		co2Value(): string {
			return this.fmtCo2Medium(this.co2 ?? 0);
		},
		powerValue(): string {
			return this.fmtW(Math.abs(this.power), POWER_UNIT.AUTO);
		},
		// mode takes priority over the raw power reading when the battery is controllable
		statusState():
			| BATTERY_MODE.HOLDDISCHARGE
			| BATTERY_MODE.HOLDCHARGE
			| BATTERY_MODE.CHARGE
			| BATTERY_MODE.DISCHARGE
			| "charging"
			| "discharging"
			| "idle" {
			if (this.controllable) {
				if (this.batteryMode === BATTERY_MODE.HOLDDISCHARGE)
					return BATTERY_MODE.HOLDDISCHARGE;
				if (this.batteryMode === BATTERY_MODE.HOLDCHARGE) return BATTERY_MODE.HOLDCHARGE;
				if (this.batteryMode === BATTERY_MODE.CHARGE) return BATTERY_MODE.CHARGE;
				if (this.batteryMode === BATTERY_MODE.DISCHARGE) return BATTERY_MODE.DISCHARGE;
			}
			const abs = Math.abs(this.power);
			if (abs < 50) return "idle";
			return this.power < 0 ? "charging" : "discharging";
		},
		powerState(): string | undefined {
			switch (this.statusState) {
				case BATTERY_MODE.HOLDDISCHARGE:
					return this.$t("battery.card.holdDischarge");
				case BATTERY_MODE.HOLDCHARGE:
					return this.$t("battery.card.holdCharge");
				case BATTERY_MODE.CHARGE:
					return this.$t("battery.card.gridCharge");
				case BATTERY_MODE.DISCHARGE:
					return this.$t("battery.card.gridDischarge");
				case "charging":
					return this.$t("battery.card.charging");
				case "discharging":
					return this.$t("battery.card.discharging");
				default:
					return undefined;
			}
		},
	},
});
</script>

<style scoped>
.value {
	font-size: 18px;
}
.values {
	display: grid;
	grid-template-columns: repeat(3, 1fr);
	align-items: start;
	gap: 0.5rem;
}
.optimizer {
	margin-top: 1rem;
	padding-top: 1rem;
	border-top: 1px solid var(--bs-border-color);
}
.values :deep(.root) {
	margin-bottom: 0;
	min-width: 0;
}
</style>
