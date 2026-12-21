<template>
	<button
		type="button"
		class="d-flex btn btn-sm btn-outline-secondary border-0 align-items-center gap-2 evcc-gray"
		:aria-expanded="open"
		@click="toggle"
	>
		<SearchIcon class="flex-shrink-0" />
		{{ $t("config.tariff.par14a.button") }}
	</button>
	<div v-if="open" class="box w-100 rounded p-3 mt-2" data-testid="par14a">
		<FormRow id="par14aOperator" class="mb-0" :label="$t('config.tariff.par14a.operator')">
			<Combobox
				id="par14aOperator"
				v-model="operator"
				:options="operators"
				:placeholder="$t('config.tariff.par14a.search')"
			/>
		</FormRow>
		<template v-if="fees">
			<div v-for="period in periods" :key="period.label" class="mt-4">
				<div class="small text-muted text-uppercase mb-1">{{ period.label }}</div>
				<div v-for="tier in period.tiers" :key="tier.name" class="row gx-3 py-1">
					<div class="col-4">{{ $t(`config.tariff.par14a.${tier.name}`) }}</div>
					<div class="col-3 text-end text-nowrap">{{ tier.price }}</div>
					<div class="col-5">
						<span
							v-for="hours in tier.hours"
							:key="hours"
							class="d-inline-block text-nowrap me-1"
						>
							{{ hours }}
						</span>
					</div>
				</div>
			</div>
			<button type="button" class="btn btn-outline-primary mt-4" @click="apply">
				{{ $t("config.tariff.par14a.apply") }}
			</button>
			<Markdown class="note small text-muted mt-3" :markdown="note" />
		</template>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import FormRow from "./FormRow.vue";
import Markdown from "./Markdown.vue";
import Combobox from "../Helper/Combobox.vue";
import SearchIcon from "../MaterialIcon/Search.vue";
import api from "@/api";
import zoneUtils from "@/mixins/zoneUtils";
import { loadServiceValues } from "./DeviceModal";
import { CURRENCY, type ServiceOption, type Zone } from "@/types/evcc";

interface Tier {
	name: "peak" | "offpeak" | "standard";
	price: number;
	hours?: string;
}

interface Fees {
	year: number;
	preliminary: boolean;
	periods: { months: string; tiers: Tier[] }[];
	charges: number;
	zones: Zone[];
}

export default defineComponent({
	name: "Par14aZones",
	components: { FormRow, Combobox, Markdown, SearchIcon },
	mixins: [zoneUtils],
	props: {
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
	},
	emits: ["apply"],
	data() {
		return {
			open: false,
			operator: "",
			operators: [] as ServiceOption[],
			fees: null as Fees | null,
		};
	},
	computed: {
		periods() {
			return (this.fees?.periods ?? []).map(({ months, tiers }) => ({
				label: this.monthsLabel(this.parseMonthsString(months)),
				tiers: tiers.map((tier) => ({
					name: tier.name,
					price: this.fmtPricePerKWh(tier.price, this.currency, true),
					hours: this.hoursLabel(tier.hours, tiers.length),
				})),
			}));
		},
		note(): string {
			const key = this.fees?.preliminary ? "feesPreliminary" : "fees";
			const fees = this.$t(`config.tariff.par14a.${key}`, { year: this.fees?.year });
			return `${fees} ${this.$t("config.tariff.par14a.source")}`;
		},
	},
	watch: {
		async operator(operator: string) {
			this.fees = null;
			if (!this.operators.some((o) => o.value === operator)) return;
			const res = await api.get("config/service/par14a/zones", { params: { operator } });
			if (this.operator === operator) this.fees = res.data;
		},
	},
	methods: {
		async toggle() {
			this.open = !this.open;
			if (this.open && !this.operators.length) {
				this.operators = (await loadServiceValues("par14a/operators")) as ServiceOption[];
			}
		},
		// one entry per range, so lines wrap between ranges only
		hoursLabel(hours: string | undefined, tiers: number): string[] {
			if (!hours) {
				return [this.$t(`config.tariff.par14a.${tiers > 1 ? "otherTimes" : "allDay"}`)];
			}
			const ranges = hours.split(",").map(this.fmtTimeRange);
			return ranges.map((r, i) => (i < ranges.length - 1 ? `${r},` : r));
		},
		apply() {
			this.$emit("apply", this.fees);
			this.open = false;
		},
	},
});
</script>

<style scoped>
.box {
	background: var(--evcc-background);
}
.note :deep(a) {
	color: inherit;
}
</style>
