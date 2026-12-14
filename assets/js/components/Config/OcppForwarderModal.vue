<template>
	<JsonModal
		name="ocppforwarder"
		:title="$t('config.ocppforwarder.editTitle')"
		:description="$t('config.ocppforwarder.description')"
		endpoint="/config/ocppforwarder"
		state-key="ocppforwarder.config"
		no-buttons
		:transform-read-values="transformReadValues"
		:transform-write-values="rulesWith"
		@open="open"
		@changed="$emit('changed')"
	>
		<template
			#default="{
				values,
				changes,
				save,
			}: {
				values: OcppForwarderRule;
				changes: boolean;
				save: (close?: boolean) => void;
			}"
		>
			<p v-if="exists" data-testid="ocppforwarder-status">
				{{ $t("config.ocppforwarder.status") }}:
				<span :class="connected(values) ? 'text-success' : 'text-danger'">
					{{ statusLabel(values) }}
				</span>
			</p>
			<div
				v-if="sessionError(values)"
				class="alert alert-danger"
				role="alert"
				data-testid="ocppforwarder-error"
			>
				{{ sessionError(values) }}
			</div>
			<FormRow
				id="ocppforwarderMode"
				:label="$t('config.ocppforwarder.mode.label')"
				:help="$t(`config.ocppforwarder.mode.help.${values.mode}`)"
			>
				<select id="ocppforwarderMode" v-model="values.mode" class="form-select">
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
				id="ocppforwarderUpstreamUrl"
				:label="$t('config.ocppforwarder.upstreamUrl')"
				:help="$t('config.ocppforwarder.upstreamUrlHelp')"
				example="wss://billing.example.com/ocpp"
			>
				<input
					id="ocppforwarderUpstreamUrl"
					v-model="values.upstreamUrl"
					type="text"
					class="form-control"
					inputmode="url"
					spellcheck="false"
					autocomplete="off"
					required
				/>
			</FormRow>
			<FormRow
				id="ocppforwarderUsername"
				:label="$t('config.ocppforwarder.username')"
				:help="$t('config.ocppforwarder.usernameHelp')"
				optional
			>
				<input
					id="ocppforwarderUsername"
					v-model="values.username"
					type="text"
					class="form-control"
					spellcheck="false"
					autocomplete="off"
				/>
			</FormRow>
			<FormRow
				id="ocppforwarderPassword"
				:label="$t('config.ocppforwarder.password')"
				:help="$t('config.ocppforwarder.passwordHelp')"
				optional
			>
				<input
					id="ocppforwarderPassword"
					v-model="values.password"
					type="password"
					class="form-control"
					autocomplete="new-password"
				/>
			</FormRow>
			<FormRow
				id="ocppforwarderUpstreamStationId"
				:label="$t('config.ocppforwarder.upstreamStationId')"
				:help="$t('config.ocppforwarder.upstreamStationIdHelp')"
				optional
			>
				<input
					id="ocppforwarderUpstreamStationId"
					v-model="values.upstreamStationId"
					type="text"
					class="form-control"
					:placeholder="values.stationId"
					spellcheck="false"
					autocomplete="off"
				/>
			</FormRow>
			<PropertyCollapsible>
				<template #advanced>
					<FormRow
						id="ocppforwarderInsecure"
						:label="$t('config.ocppforwarder.labelInsecure')"
					>
						<div class="d-flex">
							<input
								id="ocppforwarderInsecure"
								v-model="values.insecure"
								class="form-check-input"
								type="checkbox"
							/>
							<label class="form-check-label ms-2" for="ocppforwarderInsecure">
								{{ $t("config.ocppforwarder.labelCheckInsecure") }}
							</label>
						</div>
					</FormRow>
					<FormRow
						id="ocppforwarderCaCert"
						:label="$t('config.ocppforwarder.labelCaCert')"
						optional
					>
						<PropertyCertField id="ocppforwarderCaCert" v-model="values.caCert" />
					</FormRow>
				</template>
			</PropertyCollapsible>

			<div class="mt-4 d-flex justify-content-between gap-2 flex-column flex-sm-row">
				<div
					class="d-flex justify-content-between order-2 order-sm-1 gap-2 flex-grow-1 flex-sm-grow-0"
				>
					<button
						type="button"
						class="btn btn-link text-muted btn-cancel"
						data-bs-dismiss="modal"
					>
						{{ $t("config.general.cancel") }}
					</button>
					<button
						v-if="exists"
						type="button"
						class="btn btn-link text-danger"
						:disabled="removing"
						@click="remove"
					>
						{{ $t("config.general.remove") }}
					</button>
				</div>
				<button
					v-if="changes"
					type="button"
					class="btn btn-primary order-1 order-sm-2 flex-grow-1 flex-sm-grow-0 px-4"
					:disabled="!values.upstreamUrl"
					@click="save(false)"
				>
					{{ $t("config.general.save") }}
				</button>
				<button
					v-else
					type="button"
					class="btn btn-outline-primary order-1 order-sm-2 flex-grow-1 flex-sm-grow-0 px-4"
					data-bs-dismiss="modal"
				>
					{{ $t("config.general.close") }}
				</button>
			</div>
		</template>
	</JsonModal>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import JsonModal from "./JsonModal.vue";
import FormRow from "./FormRow.vue";
import PropertyCollapsible from "./PropertyCollapsible.vue";
import PropertyCertField from "./PropertyCertField.vue";
import { OCPP_FORWARDER_MODE } from "@/types/evcc";
import type { OcppForwarderRule, OcppForwarderSession } from "@/types/evcc";
import { getModal, closeModal } from "@/configModal";
import { forwardingSession } from "@/utils/ocpp";
import api from "@/api";
import store from "@/store";

export default defineComponent({
	name: "OcppForwarderModal",
	components: { JsonModal, FormRow, PropertyCollapsible, PropertyCertField },
	emits: ["changed"],
	data() {
		return { index: 0, removing: false };
	},
	computed: {
		// station the modal is editing, carried via the config modal stack
		stationId(): string {
			return getModal("ocppforwarder")?.station || "";
		},
		rules(): OcppForwarderRule[] {
			return store.state?.ocppforwarder?.config || [];
		},
		stationRules(): OcppForwarderRule[] {
			return this.rules.filter((r) => r.stationId === this.stationId);
		},
		sessions(): OcppForwarderSession[] {
			return store.state?.ocppforwarder?.status || [];
		},
		exists(): boolean {
			return this.index < this.stationRules.length;
		},
		// a station has one forwarding above reporting at most
		aboveReportTaken(): boolean {
			return this.stationRules.some(
				(r, i) => i !== this.index && r.mode !== OCPP_FORWARDER_MODE.REPORT
			);
		},
		modeOptions(): { value: OCPP_FORWARDER_MODE; label: string; disabled: boolean }[] {
			const modes = [
				OCPP_FORWARDER_MODE.REPORT,
				OCPP_FORWARDER_MODE.AUTHORIZE,
				OCPP_FORWARDER_MODE.CONTROL,
			];
			return modes.map((value) => ({
				value,
				label: this.$t(`config.ocppforwarder.mode.${value}`),
				disabled: this.aboveReportTaken && value !== OCPP_FORWARDER_MODE.REPORT,
			}));
		},
	},
	methods: {
		// a new forwarding takes the position after the station's last one
		open() {
			this.index = getModal("ocppforwarder")?.id ?? this.stationRules.length;
		},
		connected(rule: OcppForwarderRule): boolean {
			return !!forwardingSession(rule, this.sessions)?.upstreamConnected;
		},
		sessionError(rule: OcppForwarderRule): string | undefined {
			return forwardingSession(rule, this.sessions)?.error;
		},
		statusLabel(rule: OcppForwarderRule): string {
			return this.$t(
				this.connected(rule)
					? "config.ocpp.status.connected"
					: "config.ocpp.status.configured"
			);
		},
		transformReadValues(): OcppForwarderRule {
			return (
				this.stationRules[this.index] || {
					stationId: this.stationId,
					upstreamUrl: "",
					mode: OCPP_FORWARDER_MODE.REPORT,
				}
			);
		},
		// the complete rule list with this forwarding replaced, added or left out
		rulesWith(rule?: OcppForwarderRule): OcppForwarderRule[] {
			const own = [...this.stationRules];
			own.splice(this.index, 1, ...(rule ? [rule] : []));
			return [...this.rules.filter((r) => r.stationId !== this.stationId), ...own];
		},
		async remove() {
			this.removing = true;
			try {
				const res = await api.post("/config/ocppforwarder", this.rulesWith(), {
					validateStatus: (code: number) => [200, 202, 400].includes(code),
				});
				if (res.status === 200 || res.status === 202) {
					this.$emit("changed");
					await closeModal();
				}
			} catch (e) {
				console.error(e);
			}
			this.removing = false;
		},
	},
});
</script>
