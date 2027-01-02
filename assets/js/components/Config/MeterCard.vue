<template>
	<DeviceCard
		:id="`meter_${meterType}_${meter.name}`"
		:title="cardTitle"
		:name="meter.name"
		:editable="!!meter.id"
		:error="hasError"
		:badge="!!meter.deprecated"
		:disabled="!!meter.deviceDisable"
		:banner="banner"
		:data-testid="meterType"
		@edit="$emit('edit', meterType, meter.id)"
		@enable="$emit('enable')"
	>
		<template #icon>
			<VehicleIcon v-if="isVehicleIcon" :name="iconName" />
			<component :is="iconComponent" v-else />
		</template>
		<template #tags>
			<DeviceTags :tags="tags" :usage="meterType" />
		</template>
	</DeviceCard>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import type { ConfigMeter, MeterType } from "@/types/evcc";
import DeviceCard from "./DeviceCard.vue";
import DeviceTags from "./DeviceTags.vue";
import VehicleIcon from "../VehicleIcon";

export default defineComponent({
	name: "MeterCard",
	components: {
		DeviceCard,
		DeviceTags,
		VehicleIcon,
	},
	props: {
		meter: {
			type: Object as PropType<ConfigMeter>,
			required: true,
		},
		meterType: {
			type: String as PropType<MeterType>,
			required: true,
			validator: (value: MeterType) =>
				["grid", "pv", "battery", "aux", "ext", "consumer"].includes(value),
		},
		hasError: {
			type: Boolean,
			default: false,
		},
		title: {
			type: String,
		},
		tags: {
			type: Object,
			default: () => ({}),
		},
		banner: {
			type: String,
		},
	},
	emits: ["edit", "enable"],
	computed: {
		cardTitle() {
			if (this.title) {
				return this.title;
			}
			if (this.meter.deviceTitle) {
				return this.meter.deviceTitle;
			}
			if (this.meter.config?.template) {
				return this.meter.config.template;
			}
			return this.fallbackTitle;
		},
		fallbackTitle() {
			const titleMap: Partial<Record<MeterType, string>> = {
				grid: this.$t("config.grid.title"),
				pv: this.$t("config.devices.solarSystem"),
				battery: this.$t("config.devices.batteryStorage"),
				aux: this.$t("config.devices.auxMeter"),
				ext: this.$t("config.devices.extMeter"),
				consumer: this.$t("config.devices.consumer"),
			};
			return titleMap[this.meterType];
		},
		isVehicleIcon() {
			return ["aux", "ext", "consumer"].includes(this.meterType);
		},
		iconComponent() {
			const iconMap: Partial<Record<MeterType, string>> = {
				grid: "shopicon-regular-powersupply",
				pv: "shopicon-regular-sun",
				battery: "shopicon-regular-batterythreequarters",
			};
			return iconMap[this.meterType];
		},
		iconName() {
			const defaults: Partial<Record<MeterType, string>> = {
				aux: "smartconsumer",
				consumer: "generic",
				ext: "meter",
			};
			return this.meter.deviceIcon || defaults[this.meterType];
		},
	},
});
</script>
