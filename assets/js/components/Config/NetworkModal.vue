<template>
	<JsonModal
		name="network"
		:title="$t('config.network.title')"
		endpoint="/config/network"
		state-key="network"
		:transform-write-values="transformWriteValues"
		disable-remove
		@changed="$emit('changed')"
	>
		<template #default="{ values }">
			<FormRow
				id="networkPort"
				:label="$t('config.network.labelPort')"
				:help="$t('config.network.descriptionPort')"
			>
				<input
					id="networkPort"
					v-model="values.port"
					class="form-control w-50 me-2 w-50"
					type="number"
					placeholder="7070"
					required
				/>
			</FormRow>

			<FormRow
				id="networkInternalUrl"
				:label="$t('config.network.labelInternalUrl')"
				:help="$t('config.network.descriptionInternalUrl')"
			>
				<input
					id="networkInternalUrl"
					v-model="values.internalUrl"
					class="form-control"
					type="text"
					readonly
					tabindex="-1"
				/>
			</FormRow>

			<FormRow
				id="networkExternalUrl"
				:label="$t('config.network.labelExternalUrl')"
				:help="$t('config.network.descriptionExternalUrl')"
				:warning="urlPathWarning(values.externalUrl)"
				example="https://evcc.example.org"
				optional
			>
				<input
					id="networkExternalUrl"
					v-model="values.externalUrl"
					class="form-control"
					type="text"
					inputmode="url"
					autocomplete="off"
					spellcheck="false"
				/>
			</FormRow>
			<FormRow
				id="networkHost"
				:label="$t('config.network.labelHost')"
				:help="$t('config.network.descriptionHost')"
				optional
			>
				<input
					id="networkHost"
					v-model="values.host"
					class="form-control"
					spellcheck="false"
					placeholder="evcc"
				/>
			</FormRow>
		</template>
	</JsonModal>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import JsonModal from "./JsonModal.vue";
import FormRow from "./FormRow.vue";
import type { Network } from "@/types/evcc";

export default defineComponent({
	name: "NetworkModal",
	components: { FormRow, JsonModal },
	emits: ["changed"],
	methods: {
		urlPathWarning(url?: string) {
			if (!url) return undefined;
			try {
				if (new URL(url).pathname > "/") {
					return this.$t("config.network.warningUrlPath");
				}
			} catch {
				// ignore
			}
			return undefined;
		},
		transformWriteValues(values: Network) {
			const payload = { ...values };
			delete payload.internalUrl;

			return payload;
		},
	},
});
</script>
