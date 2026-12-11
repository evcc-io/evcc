<template>
	<div class="border rounded p-3 mb-3" data-testid="ocppforwarder-service">
		<div class="d-flex justify-content-between align-items-start gap-2 mb-3">
			<p v-if="status" class="mb-0" data-testid="ocppforwarder-status">
				{{ $t("config.ocppforwarder.status") }}:
				<span :class="connected ? 'text-success' : 'text-danger'">{{ statusLabel }}</span>
			</p>
			<span v-else />
			<button
				v-if="removable"
				type="button"
				class="btn btn-link btn-sm text-danger p-0"
				@click="$emit('remove')"
			>
				{{ $t("config.ocppforwarder.services.remove") }}
			</button>
		</div>
		<div
			v-if="status?.error"
			class="alert alert-danger"
			role="alert"
			data-testid="ocppforwarder-error"
		>
			{{ status.error }}
		</div>
		<FormRow
			:id="fieldId('Mode')"
			:label="$t('config.ocppforwarder.mode.label')"
			:help="$t(`config.ocppforwarder.mode.help.${mode}`)"
		>
			<select
				:id="fieldId('Mode')"
				:value="mode"
				class="form-select"
				@change="updateText('mode', $event)"
			>
				<option
					v-for="option in modeOptions"
					:key="option.value"
					:value="option.value"
					:disabled="option.disabled"
				>
					{{ option.label }}
				</option>
			</select>
		</FormRow>
		<FormRow
			:id="fieldId('UpstreamUrl')"
			:label="$t('config.ocppforwarder.upstreamUrl')"
			:help="$t('config.ocppforwarder.upstreamUrlHelp')"
			example="wss://billing.example.com/ocpp"
		>
			<input
				:id="fieldId('UpstreamUrl')"
				:value="modelValue.upstreamUrl"
				type="text"
				class="form-control"
				inputmode="url"
				spellcheck="false"
				autocomplete="off"
				required
				@input="updateText('upstreamUrl', $event)"
			/>
		</FormRow>
		<FormRow
			:id="fieldId('Username')"
			:label="$t('config.ocppforwarder.username')"
			:help="$t('config.ocppforwarder.usernameHelp')"
			optional
		>
			<input
				:id="fieldId('Username')"
				:value="modelValue.username"
				type="text"
				class="form-control"
				spellcheck="false"
				autocomplete="off"
				@input="updateText('username', $event)"
			/>
		</FormRow>
		<FormRow
			:id="fieldId('Password')"
			:label="$t('config.ocppforwarder.password')"
			:help="$t('config.ocppforwarder.passwordHelp')"
			optional
		>
			<input
				:id="fieldId('Password')"
				:value="modelValue.password"
				type="password"
				class="form-control"
				autocomplete="new-password"
				@input="updateText('password', $event)"
			/>
		</FormRow>
		<FormRow
			:id="fieldId('UpstreamStationId')"
			:label="$t('config.ocppforwarder.upstreamStationId')"
			:help="$t('config.ocppforwarder.upstreamStationIdHelp')"
			optional
		>
			<input
				:id="fieldId('UpstreamStationId')"
				:value="modelValue.upstreamStationId"
				type="text"
				class="form-control"
				:placeholder="modelValue.stationId"
				spellcheck="false"
				autocomplete="off"
				@input="updateText('upstreamStationId', $event)"
			/>
		</FormRow>
		<PropertyCollapsible>
			<template #advanced>
				<FormRow :id="fieldId('Insecure')" :label="$t('config.ocppforwarder.labelInsecure')">
					<div class="d-flex">
						<input
							:id="fieldId('Insecure')"
							:checked="modelValue.insecure"
							class="form-check-input"
							type="checkbox"
							@change="updateCheckbox('insecure', $event)"
						/>
						<label class="form-check-label ms-2" :for="fieldId('Insecure')">
							{{ $t("config.ocppforwarder.labelCheckInsecure") }}
						</label>
					</div>
				</FormRow>
				<FormRow
					:id="fieldId('CaCert')"
					:label="$t('config.ocppforwarder.labelCaCert')"
					optional
				>
					<PropertyCertField
						:id="fieldId('CaCert')"
						:model-value="modelValue.caCert"
						@update:model-value="update('caCert', $event)"
					/>
				</FormRow>
			</template>
		</PropertyCollapsible>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import FormRow from "./FormRow.vue";
import PropertyCollapsible from "./PropertyCollapsible.vue";
import PropertyCertField from "./PropertyCertField.vue";
import { OCPP_FORWARDER_MODE } from "@/types/evcc";
import type { OcppForwarderRule, OcppForwarderSession } from "@/types/evcc";

export default defineComponent({
	name: "OcppForwarderService",
	components: { FormRow, PropertyCollapsible, PropertyCertField },
	props: {
		modelValue: { type: Object as PropType<OcppForwarderRule>, required: true },
		status: { type: Object as PropType<OcppForwarderSession>, default: undefined },
		index: { type: Number, required: true },
		removable: { type: Boolean, default: false },
		// another service of the station already goes beyond reporting
		beyondReportTaken: { type: Boolean, default: false },
	},
	emits: ["update:modelValue", "remove"],
	computed: {
		mode(): OCPP_FORWARDER_MODE {
			return this.modelValue.mode || OCPP_FORWARDER_MODE.CONTROL;
		},
		modeOptions(): { value: OCPP_FORWARDER_MODE; label: string; disabled: boolean }[] {
			const modes = [
				OCPP_FORWARDER_MODE.AUTHORIZE,
				OCPP_FORWARDER_MODE.REPORT,
				OCPP_FORWARDER_MODE.CONTROL,
			];
			return modes.map((value) => ({
				value,
				label: this.$t(`config.ocppforwarder.mode.${value}`),
				disabled: this.beyondReportTaken && value !== OCPP_FORWARDER_MODE.REPORT,
			}));
		},
		connected(): boolean {
			return !!this.status?.upstreamConnected;
		},
		statusLabel(): string {
			return this.$t(
				this.connected ? "config.ocpp.status.connected" : "config.ocpp.status.configured"
			);
		},
	},
	methods: {
		fieldId(name: string): string {
			return `ocppforwarderService${this.index}${name}`;
		},
		update(field: keyof OcppForwarderRule, value: string | boolean | undefined) {
			this.$emit("update:modelValue", { ...this.modelValue, [field]: value });
		},
		updateText(field: keyof OcppForwarderRule, event: Event) {
			this.update(field, (event.target as HTMLInputElement).value);
		},
		updateCheckbox(field: keyof OcppForwarderRule, event: Event) {
			this.update(field, (event.target as HTMLInputElement).checked);
		},
	},
});
</script>
