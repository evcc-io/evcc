<template>
	<JsonModal
		name="modbuscertificate"
		:title="$t('config.modbuscertificate.title')"
		:description="$t('config.modbuscertificate.description')"
		endpoint="/config/modbuscertificate"
		state-key="modbusCertificate"
		:disable-remove="!configured"
		:confirm-remove="$t('config.modbuscertificate.removeConfirm')"
		@open="error = ''"
		@changed="$emit('changed')"
	>
		<template #default="{ values }: { values: Partial<Certificate> }">
			<p v-if="configured">{{ $t("config.modbuscertificate.replaceHint") }}</p>
			<div v-else class="mb-4">
				<p v-if="error" class="text-danger">{{ error }}</p>
				<button
					type="button"
					class="btn btn-outline-primary"
					:disabled="creating"
					@click="create"
				>
					{{ $t("config.modbuscertificate.create") }}
				</button>
				<h6 class="mt-4">{{ $t("config.modbuscertificate.upload") }}</h6>
			</div>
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
import api from "@/api";
import store from "@/store";
import { closeModal } from "@/configModal";
import JsonModal from "./JsonModal.vue";
import FormRow from "./FormRow.vue";
import PropertyCertField from "./PropertyCertField.vue";

export default defineComponent({
	name: "ModbusCertificateModal",
	components: { JsonModal, FormRow, PropertyCertField },
	emits: ["changed"],
	data() {
		return { creating: false, error: "" };
	},
	computed: {
		configured(): boolean {
			return !!store.state?.modbusCertificate;
		},
	},
	methods: {
		async create() {
			this.creating = true;
			this.error = "";
			try {
				const res = await api.post("/config/modbuscertificate/create", undefined, {
					validateStatus: (code) => [200, 400, 500].includes(code),
				});
				if (res.status === 200) {
					this.$emit("changed");
					await closeModal();
				} else {
					this.error = res.data.error;
				}
			} catch (e) {
				console.error(e);
			}
			this.creating = false;
		},
	},
});
</script>
