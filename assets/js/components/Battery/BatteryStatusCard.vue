<template>
	<Card data-testid="battery-status-card">
		<div class="layout">
			<div class="identity">
				<BatteryFill
					class="identity__fill"
					:soc="soc"
					:pv-share="pvShare"
					:power="power"
					:mode="controllable ? batteryMode : undefined"
				/>
				<div class="identity__title text-truncate" :style="{ color }" :title="title">
					{{ title }}
				</div>
				<h3 class="value identity__soc m-0 fw-bold" :style="{ color }">
					{{ fmtPercentage(soc) }}
				</h3>
				<div v-if="hasSolarShare" class="identity__mix">
					{{ solarValue }} {{ $t("battery.card.pvShare") }}
				</div>
			</div>

			<div class="metrics" :class="{ 'metrics--stored': hasStored, 'metrics--wide': wide }">
				<LabelAndValue
					class="metrics__energy"
					:label="$t('battery.card.energy')"
					:value="energyKWh"
					:valueFmt="energyFmt"
					:extraValue="energySub"
				>
					<template v-if="!hasCapacity" #default>
						<div class="text-warning">{{ $t("battery.card.capacityMissing") }}</div>
						<router-link v-if="configRoute" :to="configRoute" class="small">
							{{ $t("battery.card.configure") }}
						</router-link>
					</template>
				</LabelAndValue>

				<LabelAndValue
					class="metrics__power"
					:label="$t('battery.card.power')"
					:value="powerValue"
					:extraValue="powerState"
				/>

				<template v-if="hasStored">
					<div class="metrics__rule" aria-hidden="true" />
					<LabelAndValue
						class="metrics__price"
						:label="$t('battery.card.price')"
						:value="priceValue"
						:extraValue="$t('battery.card.perKWh')"
					>
						<template v-if="!priceValue" #default>
							<div class="text-muted small">{{ $t("energy.stat.noPrice") }}</div>
							<router-link to="/config#tariffs" class="small">
								{{ $t("battery.card.configure") }}
							</router-link>
						</template>
					</LabelAndValue>
					<LabelAndValue
						class="metrics__co2"
						:label="$t('battery.card.co2')"
						:value="co2Value"
						:extraValue="$t('battery.card.perKWh')"
					>
						<template v-if="!co2Value" #default>
							<div class="text-muted small">{{ $t("energy.stat.noCo2") }}</div>
							<router-link to="/config#tariffs" class="small">
								{{ $t("battery.card.configure") }}
							</router-link>
						</template>
					</LabelAndValue>
				</template>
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
import BatteryFill from "./BatteryFill.vue";
import OptimizerInfo from "./OptimizerInfo.vue";
import { BATTERY_MODE, CURRENCY, type BatteryForecast, type BatterySuggestion } from "@/types/evcc";

export default defineComponent({
	name: "BatteryStatusCard",
	components: { Card, LabelAndValue, BatteryFill, OptimizerInfo },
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
		hasSolarShare(): boolean {
			return typeof this.pvShare === "number";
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
.layout {
	display: grid;
	grid-template-columns: auto minmax(0, 1fr);
	align-items: stretch;
}
.identity {
	grid-row: 1;
	display: flex;
	flex-direction: column;
	align-items: center;
	gap: 0.25rem;
	width: 6.25rem;
	min-width: 0;
}
.identity__fill {
	flex: 1 1 auto;
	height: auto;
	min-height: 3.75rem;
}
.identity__title,
.identity__soc,
.identity__mix {
	flex: 0 0 auto;
}
.identity__title {
	max-width: 100%;
	min-height: 1.2em;
	text-transform: uppercase;
	font-size: 14px;
	line-height: 1.2;
	text-align: center;
}
.identity__soc {
	line-height: 1.2;
}
.identity__mix {
	font-size: 12px;
	line-height: 1.25;
	text-align: center;
	white-space: nowrap;
}
.metrics {
	display: grid;
	grid-template-columns: minmax(0, 1fr) max-content minmax(0, 1fr) max-content minmax(0, 1fr);
	justify-items: center;
	align-items: start;
	min-width: 0;
}
.metrics__energy {
	grid-column: 2;
	grid-row: 1;
}
.metrics__power {
	grid-column: 4;
	grid-row: 1;
}
.metrics__rule {
	grid-column: 2 / 5;
	grid-row: 2;
	justify-self: stretch;
	width: 100%;
	margin-block: 1rem;
	border-top: 1px solid var(--bs-border-color);
}
.metrics__price {
	grid-column: 2;
	grid-row: 3;
}
.metrics__co2 {
	grid-column: 4;
	grid-row: 3;
}
@media (--lg-and-up) {
	/* card gap plus both card paddings, lines up with two device cards below */
	.metrics--wide.metrics--stored {
		grid-template-columns:
			minmax(0, 1fr) max-content minmax(0, 1fr) max-content minmax(0, 1fr)
			auto
			minmax(0, 1fr) max-content minmax(0, 1fr) max-content minmax(0, 1fr);
	}
	.metrics--wide.metrics--stored .metrics__rule {
		grid-column: 6;
		grid-row: 1;
		justify-self: stretch;
		align-self: stretch;
		width: auto;
		margin-block: 0;
		border-top: 0;
		border-left: 1px solid var(--bs-border-color);
	}
	.metrics--wide.metrics--stored .metrics__price {
		grid-column: 8;
		grid-row: 1;
	}
	.metrics--wide.metrics--stored .metrics__co2 {
		grid-column: 10;
		grid-row: 1;
	}
}
.metrics :deep(.root) {
	margin-bottom: 0;
	min-width: 0;
	text-align: center;
}
.metrics :deep(.value) {
	white-space: nowrap;
}
</style>
