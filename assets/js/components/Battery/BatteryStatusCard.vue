<template>
	<Card data-testid="battery-status-card">
		<div :class="{ 'groups--wide': wide }">
			<div class="values">
				<LabelAndValue :label="title" :color="color" align="start">
					<h3
						class="value m-0 fw-bold d-flex align-items-center gap-2"
						:style="{ color }"
					>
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

			<div v-if="hasStored" class="values stored">
				<LabelAndValue
					:label="$t('battery.card.price')"
					:value="priceValue"
					:extraValue="$t('battery.card.perKWh')"
					align="start"
				>
					<template v-if="!priceValue" #default>
						<div class="text-muted small">{{ $t("energy.stat.noPrice") }}</div>
						<router-link to="/config#tariffs" class="small">
							{{ $t("battery.card.configure") }}
						</router-link>
					</template>
				</LabelAndValue>
				<LabelAndValue
					class="text-center"
					:label="$t('battery.card.co2')"
					:value="co2Value"
					:extraValue="$t('battery.card.perKWh')"
					align="center"
				>
					<template v-if="!co2Value" #default>
						<div class="text-muted small">{{ $t("energy.stat.noCo2") }}</div>
						<router-link to="/config#tariffs" class="small">
							{{ $t("battery.card.configure") }}
						</router-link>
					</template>
				</LabelAndValue>
				<LabelAndValue
					v-if="solarValue"
					class="text-end"
					:label="$t('battery.card.pvShare')"
					:value="solarValue"
					:extraValue="solarEnergy"
					align="end"
				/>
			</div>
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
		price: Number,
		co2: Number,
		pvShare: Number,
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
		wide: Boolean, // both value groups side by side on large screens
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
		hasStored(): boolean {
			return [this.price, this.co2, this.pvShare].some((v) => typeof v === "number");
		},
		priceValue(): string | undefined {
			const { price } = this;
			return typeof price === "number"
				? this.fmtPricePerKWh(price, this.currency, true)
				: undefined;
		},
		co2Value(): string | undefined {
			return typeof this.co2 === "number" ? this.fmtCo2Short(this.co2) : undefined;
		},
		solarValue(): string | undefined {
			const { pvShare } = this;
			return typeof pvShare === "number" ? this.fmtPercentage(pvShare * 100) : undefined;
		},
		solarEnergy(): string | undefined {
			const { pvShare } = this;
			return typeof pvShare === "number" && this.hasCapacity
				? this.energyFmt(pvShare * this.energyKWh)
				: undefined;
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
@import "../../../css/breakpoints.css";

.value {
	font-size: 18px;
}
.values {
	display: grid;
	grid-template-columns: repeat(3, 1fr);
	align-items: start;
	gap: 0.5rem;
}
.stored {
	margin-top: 1rem;
	padding-top: 1rem;
	border-top: 1px solid var(--bs-border-color);
}
@media (--lg-and-up) {
	/* card gap plus both card paddings, lines up with two device cards below */
	.groups--wide {
		position: relative;
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: 1fr;
		gap: 4.5rem;
	}
	.groups--wide .stored {
		margin-top: 0;
		padding-top: 0;
		border-top: 0;
	}
	.groups--wide .stored::before {
		content: "";
		position: absolute;
		inset: 0 auto 0 50%;
		border-left: 1px solid var(--bs-border-color);
	}
}
.values :deep(.root) {
	margin-bottom: 0;
	min-width: 0;
}
</style>
