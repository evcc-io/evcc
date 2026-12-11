<template>
	<IconSelectGroup>
		<IconSelectItem
			v-for="option in options"
			:key="option.value"
			:active="chart === option.value"
			:title="$t(`energy.consumers.chart.${option.value}`)"
			@click="$emit('update:chart', option.value)"
		>
			<component :is="option.icon" />
		</IconSelectItem>
	</IconSelectGroup>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import IconSelectGroup from "../Helper/IconSelectGroup.vue";
import IconSelectItem from "../Helper/IconSelectItem.vue";
import BarChartIcon from "../MaterialIcon/BarChart.vue";
import FullStackedBarChartIcon from "../MaterialIcon/FullStackedBarChart.vue";
import TreemapIcon from "../MaterialIcon/Treemap.vue";
import { ENTITY_CHART, GROUP_CHART } from "./types";

const OPTIONS = [
	{ value: ENTITY_CHART.BARS, icon: BarChartIcon },
	{ value: ENTITY_CHART.PATTERN, icon: FullStackedBarChartIcon },
];
// a pattern has one color, entities with a color each show their shares instead
const GROUP_OPTIONS = [
	{ value: GROUP_CHART.BARS, icon: BarChartIcon },
	{ value: GROUP_CHART.TREEMAP, icon: TreemapIcon },
];

export default defineComponent({
	name: "EntityChartToggle",
	components: { IconSelectGroup, IconSelectItem },
	props: {
		chart: { type: String as PropType<ENTITY_CHART | GROUP_CHART>, default: ENTITY_CHART.BARS },
		// several entities with a color each
		grouped: Boolean,
	},
	emits: ["update:chart"],
	computed: {
		options() {
			return this.grouped ? GROUP_OPTIONS : OPTIONS;
		},
	},
});
</script>
