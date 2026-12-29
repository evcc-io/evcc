<template>
	<JsonModal
		name="modbuscertificate"
		:title="$t('config.modbuscertificate.title')"
		:description="$t('config.modbuscertificate.description')"
		endpoint="/config/modbuscertificate"
		state-key="modbusCertificate"
		:disable-remove="!configured"
		:confirm-remove="$t('config.modbuscertificate.removeConfirm')"
		@changed="$emit('changed')"
	>
		<template #default="{ values }: { values: Partial<Certificate> }">
			<p v-if="configured">{{ $t("config.modbuscertificate.replaceHint") }}</p>
			<FormRow
				id="modbusCertificatePublic"
				:label="$t('config.modbuscertificate.public')"
				:help="$t('config.modbuscertificate.publicHelp')"
			>
				<PropertyCertField id="modbusCertificatePublic" v-model="values.public" required />
			</FormRow>
			<FormRow
				id="modbusCertificatePrivate"
				:label="$t('config.modbuscertificate.private')"
				:help="$t('config.modbuscertificate.privateHelp')"
			>
				<PropertyCertField
					id="modbusCertificatePrivate"
					v-model="values.private"
					required
				/>
			</FormRow>
		</template>
	</JsonModal>
</template>

<script lang="ts">
import { defineComponent } from "vue";
// oxlint-disable-next-line typescript/no-unused-vars
import type { Certificate } from "@/types/evcc";
import store from "@/store";
import JsonModal from "./JsonModal.vue";
import FormRow from "./FormRow.vue";
import PropertyCertField from "./PropertyCertField.vue";

export default defineComponent({
	name: "ModbusCertificateModal",
	components: { JsonModal, FormRow, PropertyCertField },
	emits: ["changed"],
	computed: {
		configured(): boolean {
			return !!store.state?.modbusCertificate?.public;
		},
	},
});
</script>
