<template>
	<!-- remount when the unit changes: AnimatedNumber keeps the formatter from mount -->
	<StatRow
		:key="currencyMode ? 'currency' : 'energy'"
		:stats="stats"
		inline
		:selected="selected"
		@select="select"
	/>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import StatRow from "./StatRow.vue";
import formatter from "@/mixins/formatter";
import colors from "@/colors";
import { CURRENCY } from "@/types/evcc";
import type { FlowCost, StatItem } from "./types";

// what came from and went to the grid, with cost and revenue when there is a tariff
export default defineComponent({
	name: "GridStats",
	components: { StatRow },
	mixins: [formatter],
	props: {
		importEnergy: { type: Number, default: 0 }, // kWh, metered
		exportEnergy: { type: Number, default: 0 },
		cost: { type: Object as PropType<FlowCost> },
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
		// money first, energy as the subline
		currencyMode: Boolean,
		// same flip as the bar chart, so a credit keeps the bar sign
		currencySign: { type: Number as PropType<1 | -1>, default: 1 },
		// the pattern draws one direction as a positive amount
		plotSign: { type: Boolean, default: true },
		// the direction the chart shows, set while it shows one of them only
		direction: String as PropType<"import" | "export">,
	},
	emits: ["update:direction"],
	computed: {
		selected(): string | undefined {
			if (!this.direction) return undefined;
			return this.direction === "export" ? "gridExport" : "gridImport";
		},
		stats(): StatItem[] {
			const cost = this.cost;
			const moneyFirst = this.currencyMode;
			const stat = (key: "energy" | "returnEnergy", energy: number, money?: number) => {
				const swap = moneyFirst && money !== undefined;
				const plotted =
					money === undefined
						? undefined
						: this.plotSign
							? (key === "returnEnergy" ? -money : money) * this.currencySign
							: money;
				return {
					key: key === "energy" ? "gridImport" : "gridExport",
					label: this.$t(`energy.direction.grid.${key}`),
					number: swap ? plotted : energy,
					format: swap
						? (v: number) => this.fmtMoneyWithSymbol(v, this.currency)
						: (v: number) => this.fmtKWh(v),
					sub: swap
						? this.fmtKWh(energy)
						: money === undefined
							? ""
							: this.fmtMoneyWithSymbol(money, this.currency),
				};
			};
			const exportStat = {
				...stat("returnEnergy", this.exportEnergy, cost?.export),
				// the yellow reads on dark only, on light the number keeps the text color
				accent: colors.dark ? "text-export" : undefined,
			};
			const importStat = stat("energy", this.importEnergy, cost?.import);
			// top of the chart first: energy export above import, currency import above export
			return this.currencyMode ? [importStat, exportStat] : [exportStat, importStat];
		},
	},
	methods: {
		select(key: string) {
			this.$emit("update:direction", key === "gridExport" ? "export" : "import");
		},
	},
});
</script>
