<template>
	<DeviceCard
		:id="`tariff_${tariffType}_${tariff.name}`"
		:title="cardTitle"
		:name="tariff.name"
		:editable="!!tariff.id"
		:error="hasError"
		:badge="!!tariff.deprecated"
		:disabled="!!tariff.deviceDisable"
		:data-testid="`tariff-${tariffType}`"
		@edit="$emit('edit', tariffType, tariff.id)"
		@enable="$emit('enable')"
	>
		<template #icon>
			<component :is="iconComponent" />
		</template>
		<template #tags>
			<DeviceTags :tags="tags" :currency="currency" />
		</template>
	</DeviceCard>
</template>

<script lang="ts">
import "@h2d2/shopicons/es/regular/invoice";
import "@h2d2/shopicons/es/regular/receivepayment";
import "@h2d2/shopicons/es/regular/eco1";
import "@h2d2/shopicons/es/regular/clock";
import "@h2d2/shopicons/es/regular/sun";
import "@h2d2/shopicons/es/regular/thermometerhalf";
import { type PropType } from "vue";
import type { TariffType, CURRENCY } from "@/types/evcc";
import DeviceCard from "./DeviceCard.vue";
import DeviceTags from "./DeviceTags.vue";

export type ConfigTariff = {
	id: number;
	name: string;
	deviceTitle?: string;
	deviceDisable?: boolean;
	deprecated?: boolean;
	config?: {
		template?: string;
	};
};

export default {
	name: "TariffCard",
	components: {
		DeviceCard,
		DeviceTags,
	},
	props: {
		tariff: { type: Object as PropType<ConfigTariff>, required: true },
		tariffType: { type: String as PropType<TariffType>, required: true },
		hasError: { type: Boolean, default: false },
		title: String,
		tags: { type: Object, default: () => ({}) },
		currency: { type: String as PropType<CURRENCY> },
	},
	emits: ["edit", "enable"],
	computed: {
		cardTitle(): string {
			if (this.title) {
				return this.title;
			}
			if (this.tariff.deviceTitle) {
				return this.tariff.deviceTitle;
			}
			return this.$t(`config.tariff.type.${this.tariffType}`);
		},
		iconComponent(): string {
			const iconMap: Record<TariffType, string> = {
				grid: "shopicon-regular-invoice",
				feedIn: "shopicon-regular-receivepayment",
				co2: "shopicon-regular-eco1",
				planner: "shopicon-regular-clock",
				solar: "shopicon-regular-sun",
				temperature: "shopicon-regular-thermometerhalf",
			};
			return iconMap[this.tariffType];
		},
	},
};
</script>
