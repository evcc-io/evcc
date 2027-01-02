<template>
	<FormRow
		:id="formId('modbusTimeout')"
		:label="$t('config.modbus.timeout')"
		:help="$t('config.modbus.timeoutHint')"
	>
		<PropertyField
			:id="formId('modbusTimeout')"
			property="timeout"
			type="Duration"
			:label="$t('config.modbus.timeout')"
			class="me-2"
			:model-value="timeout"
			@update:model-value="(v) => $emit('update:timeout', v)"
		/>
	</FormRow>
	<FormRow
		:id="formId('modbusDelay')"
		:label="$t('config.modbus.delay')"
		:help="$t('config.modbus.delayHint')"
	>
		<PropertyField
			:id="formId('modbusDelay')"
			property="delay"
			type="Duration"
			:label="$t('config.modbus.delay')"
			class="me-2"
			:model-value="delay"
			@update:model-value="(v) => $emit('update:delay', v)"
		/>
	</FormRow>
	<FormRow
		v-if="showTls"
		:id="formId('modbusEncryptionNone')"
		:label="$t('config.modbus.encryption')"
		:help="encryptionHint"
	>
		<div class="btn-group" role="group">
			<template v-for="option in encryptionOptions" :key="option.value">
				<input
					:id="formId(option.id)"
					v-model="encryption"
					type="radio"
					class="btn-check"
					:name="formId('modbusEncryption')"
					:value="option.value"
					tabindex="0"
					autocomplete="off"
				/>
				<label class="btn btn-outline-primary" :for="formId(option.id)">
					{{ option.name }}
				</label>
			</template>
		</div>
	</FormRow>
	<template v-if="showTls && tls">
		<FormRow
			:id="formId('modbusClientCert')"
			:label="$t('config.modbus.clientCert')"
			:help="$t('config.modbus.clientCertHint')"
			optional
		>
			<PropertyCertField
				:id="formId('modbusClientCert')"
				:model-value="clientcert"
				:required="!!clientkey"
				@update:model-value="(v) => $emit('update:clientcert', v)"
			/>
		</FormRow>
		<FormRow
			:id="formId('modbusClientKey')"
			:label="$t('config.modbus.clientKey')"
			:help="$t('config.modbus.clientKeyHint')"
			optional
		>
			<PropertyCertField
				:id="formId('modbusClientKey')"
				:model-value="clientkey"
				:required="!!clientcert"
				@update:model-value="(v) => $emit('update:clientkey', v)"
			/>
		</FormRow>
	</template>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import FormRow from "../FormRow.vue";
import PropertyField from "../PropertyField.vue";
import PropertyCertField from "../PropertyCertField.vue";

type Encryption = "none" | "tls" | "insecure";

export default defineComponent({
	name: "ModbusAdvanced",
	components: { FormRow, PropertyField, PropertyCertField },
	props: {
		componentId: { type: String, required: true },
		delay: [Number, String],
		timeout: [Number, String],
		tls: Boolean,
		insecure: Boolean,
		clientcert: String,
		clientkey: String,
		showTls: Boolean,
	},
	emits: [
		"update:delay",
		"update:timeout",
		"update:tls",
		"update:insecure",
		"update:clientcert",
		"update:clientkey",
	],
	computed: {
		encryption: {
			get(): Encryption {
				if (!this.tls) return "none";
				return this.insecure ? "insecure" : "tls";
			},
			set(value: Encryption) {
				this.$emit("update:tls", value !== "none");
				this.$emit("update:insecure", value === "insecure");
			},
		},
		encryptionOptions() {
			return [
				{
					id: "modbusEncryptionNone",
					value: "none",
					name: this.$t("config.modbus.encryptionValueNone"),
				},
				{
					id: "modbusEncryptionTls",
					value: "tls",
					name: this.$t("config.modbus.encryptionValueTls"),
				},
				{
					id: "modbusEncryptionInsecure",
					value: "insecure",
					name: this.$t("config.modbus.encryptionValueInsecure"),
				},
			];
		},
		encryptionHint(): string {
			const hints: Record<Encryption, string> = {
				none: this.$t("config.modbus.encryptionHintNone"),
				tls: this.$t("config.modbus.encryptionHintTls"),
				insecure: this.$t("config.modbus.encryptionHintInsecure"),
			};
			return hints[this.encryption];
		},
	},
	methods: {
		formId(name: string): string {
			return `${name}-${this.componentId}`;
		},
	},
});
</script>
