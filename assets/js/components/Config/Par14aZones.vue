<template>
	<div data-testid="par14a-zones">
		<h6 class="mb-3">{{ $t("config.tariff.par14a.title") }}</h6>
		<FormRow
			id="par14aOperator"
			:label="$t('config.tariff.par14a.operator')"
			:help="$t('config.tariff.par14a.help')"
			optional
		>
			<Combobox id="par14aOperator" v-model="operator" :options="operators" />
		</FormRow>
		<FormRow v-if="modules.length" id="par14aModule" :label="$t('config.tariff.par14a.module')">
			<select id="par14aModule" v-model="module" class="form-select">
				<option v-for="m in modules" :key="m.value" :value="m.value">
					{{ m.label }} ({{ m.hint }})
				</option>
			</select>
		</FormRow>
		<button
			type="button"
			class="btn btn-outline-secondary mb-4"
			:disabled="!module"
			data-testid="par14a-apply"
			@click="apply"
		>
			{{ $t("config.tariff.par14a.apply") }}
		</button>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import FormRow from "./FormRow.vue";
import Combobox from "../Helper/Combobox.vue";
import api from "@/api";
import { loadServiceValues, type DeviceValues } from "./DeviceModal";
import type { ServiceOption } from "@/types/evcc";

export default defineComponent({
	name: "Par14aZones",
	components: { FormRow, Combobox },
	props: {
		values: { type: Object as PropType<DeviceValues>, required: true },
	},
	data() {
		// generated zones name operator and module in their comment
		const [, operator = "", module = ""] =
			this.values["chargesZones"]?.[0]?.comment?.match(/^§14a (.+), Modul (\d)$/) ?? [];
		return {
			operator,
			module,
			operators: [] as ServiceOption[],
			modules: [] as ServiceOption[],
		};
	},
	watch: {
		operator: {
			async handler(operator: string) {
				this.modules = (await loadServiceValues(
					`par14a/modules?operator=${encodeURIComponent(operator)}`
				)) as ServiceOption[];
				if (!this.modules.some((m) => m.value === this.module)) {
					this.module = this.modules[0]?.value ?? "";
				}
			},
			immediate: true,
		},
	},
	async mounted() {
		this.operators = (await loadServiceValues("par14a/operators")) as ServiceOption[];
	},
	methods: {
		async apply() {
			const params = {
				operator: this.operator,
				module: this.module,
				charges: this.values["charges"] || 0,
			};
			const res = await api.get("config/service/par14a/zones", { params });
			this.values["chargesZones"] = res.data;
		},
	},
});
</script>
