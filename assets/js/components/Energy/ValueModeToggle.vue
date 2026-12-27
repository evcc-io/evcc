<template>
	<IconSelectGroup>
		<IconSelectItem
			v-for="option in options"
			:key="option.value"
			:active="mode === option.value"
			:title="$t(`energy.chart.${option.value}`)"
			@click="$emit('update:mode', option.value)"
		>
			<component :is="option.icon" />
		</IconSelectItem>
	</IconSelectGroup>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import IconSelectGroup from "../Helper/IconSelectGroup.vue";
import IconSelectItem from "../Helper/IconSelectItem.vue";
import EnergyIcon from "../MaterialIcon/Energy.vue";
import DynamicPriceIcon from "../MaterialIcon/DynamicPrice.vue";
import { VALUE_MODE } from "./types";

const OPTIONS = [
	{ value: VALUE_MODE.ENERGY, icon: EnergyIcon },
	{ value: VALUE_MODE.CURRENCY, icon: DynamicPriceIcon },
];

export default defineComponent({
	name: "ValueModeToggle",
	components: { IconSelectGroup, IconSelectItem },
	props: {
		mode: { type: String as PropType<VALUE_MODE>, default: VALUE_MODE.ENERGY },
	},
	emits: ["update:mode"],
	computed: {
		options() {
			return OPTIONS;
		},
	},
});
</script>
