<template>
	<div v-if="days.length" class="row gx-2 mt-1">
		<div v-for="day in days" :key="day.key" class="col-4" :class="`text-${day.align}`">
			<small>
				<span class="text-gray">{{ day.label }}</span>
				<br />
				<div
					class="d-flex flex-column flex-md-row column-gap-2"
					:class="`justify-content-md-${day.align}`"
				>
					<span class="text-primary fw-bold">{{ day.energy }}</span>
					<span v-if="day.note" class="text-gray">{{ day.note }}</span>
				</div>
			</small>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import type { UiSolarDetails } from "@/types/evcc";
import { solarDay } from "@/utils/forecast";
import { addDays } from "@/utils/time";

export default defineComponent({
	name: "SolarDetails",
	mixins: [formatter],
	props: {
		solar: { type: Object as PropType<UiSolarDetails> },
	},
	computed: {
		days(): {
			key: string;
			energy: string;
			label: string;
			align: string;
			note: string;
		}[] {
			const s = this.solar;
			if (!s) return [];
			const dayAfterLabel = this.weekdayLong(addDays(new Date(), 2));
			const today = solarDay(s, 0);
			const dayAfterTomorrow = solarDay(s, 2);
			const days = [
				{
					key: "today",
					energy: today?.remaining,
					label: this.$t("forecast.solar.today"),
					align: "start",
					note: this.$t("forecast.solar.remaining"),
				},
				{
					key: "tomorrow",
					energy: solarDay(s, 1)?.energy,
					label: this.$t("forecast.solar.tomorrow"),
					align: "center",
					note: "",
				},
				{
					key: "dayAfterTomorrow",
					energy: dayAfterTomorrow?.energy,
					label: dayAfterLabel,
					align: "end",
					note:
						dayAfterTomorrow && !dayAfterTomorrow.complete
							? this.$t("forecast.solar.partly")
							: "",
				},
			];
			return days.map((d) => ({
				key: d.key,
				energy: d.energy ? this.fmtWh(d.energy, POWER_UNIT.AUTO) : "-",
				label: d.label,
				align: d.align,
				note: d.energy ? d.note : "",
			}));
		},
	},
});
</script>
