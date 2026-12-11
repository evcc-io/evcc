<template>
	<JsonModal
		name="ocppforwarder"
		:title="$t('config.ocppforwarder.editTitle')"
		:description="$t('config.ocppforwarder.description')"
		endpoint="/config/ocppforwarder"
		state-key="ocppforwarder.config"
		store-values-in-array
		no-buttons
		:transform-read-values="transformReadValues"
		:transform-write-values="transformWriteValues"
		@changed="$emit('changed')"
	>
		<template
			#default="{
				values,
				changes,
				save,
			}: {
				values: OcppForwarderRule[];
				changes: boolean;
				save: (close?: boolean) => void;
			}"
		>
			<OcppForwarderService
				v-for="(service, index) in values"
				:key="index"
				:model-value="service"
				:status="sessionFor(service)"
				:index="index"
				:removable="values.length > 1"
				:beyond-report-taken="beyondReportTaken(values, index)"
				@update:model-value="setService(values, index, $event)"
				@remove="removeService(values, index)"
			/>
			<button
				type="button"
				class="btn btn-sm btn-outline-secondary"
				data-testid="ocppforwarder-add-service"
				@click="addService(values)"
			>
				{{ $t("config.ocppforwarder.services.add") }}
			</button>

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
						v-if="ruleExists"
						type="button"
						class="btn btn-link text-danger"
						:disabled="removing"
						@click="removeRule"
					>
						{{ $t("config.general.remove") }}
					</button>
				</div>
				<button
					v-if="changes"
					type="button"
					class="btn btn-primary order-1 order-sm-2 flex-grow-1 flex-sm-grow-0 px-4"
					:disabled="servicesIncomplete(values)"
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
import OcppForwarderService from "./OcppForwarderService.vue";
import { OCPP_FORWARDER_MODE } from "@/types/evcc";
import type { OcppForwarderRule, OcppForwarderSession } from "@/types/evcc";
import { getModal, closeModal } from "@/configModal";
import api from "@/api";
import store from "@/store";

// a rule without a mode predates modes: readOnly meant authorize
const effectiveMode = (rule: OcppForwarderRule): OCPP_FORWARDER_MODE =>
	rule.mode || (rule.readOnly ? OCPP_FORWARDER_MODE.AUTHORIZE : OCPP_FORWARDER_MODE.CONTROL);

const withMode = (rule: OcppForwarderRule): OcppForwarderRule => {
	const { readOnly, ...rest } = rule;
	return { ...rest, mode: effectiveMode({ ...rest, readOnly }) };
};

export default defineComponent({
	name: "OcppForwarderModal",
	components: { JsonModal, OcppForwarderService },
	emits: ["changed"],
	data() {
		return { removing: false };
	},
	computed: {
		// station id the modal is editing, carried via the config modal stack
		targetStationId(): string {
			return getModal("ocppforwarder")?.station || "";
		},
		rules(): OcppForwarderRule[] {
			return store.state?.ocppforwarder?.config || [];
		},
		ruleExists(): boolean {
			return this.rules.some((r) => r.stationId === this.targetStationId);
		},
		sessions(): OcppForwarderSession[] {
			return (store.state?.ocppforwarder?.status || []).filter(
				(s) => s.chargerId === this.targetStationId
			);
		},
	},
	methods: {
		// the session of the service that goes beyond reporting, or the reporting one with the same upstream
		sessionFor(rule: OcppForwarderRule): OcppForwarderSession | undefined {
			if (effectiveMode(rule) !== OCPP_FORWARDER_MODE.REPORT) {
				return this.sessions.find((s) => s.mode !== OCPP_FORWARDER_MODE.REPORT);
			}
			const url = (rule.upstreamUrl || "").replace(/\/+$/, "");
			return this.sessions.find(
				(s) =>
					s.mode === OCPP_FORWARDER_MODE.REPORT &&
					s.upstreamUrl === url &&
					(s.upstreamStationId || "") === (rule.upstreamStationId || "")
			);
		},
		beyondReportTaken(services: OcppForwarderRule[], index: number): boolean {
			return services.some(
				(s, i) => i !== index && effectiveMode(s) !== OCPP_FORWARDER_MODE.REPORT
			);
		},
		servicesIncomplete(services: OcppForwarderRule[]): boolean {
			return services.length === 0 || services.some((s) => !s.upstreamUrl);
		},
		addService(services: OcppForwarderRule[]) {
			services.push({
				stationId: this.targetStationId,
				upstreamUrl: "",
				mode: OCPP_FORWARDER_MODE.REPORT,
			});
		},
		setService(services: OcppForwarderRule[], index: number, service: OcppForwarderRule) {
			services[index] = service;
		},
		removeService(services: OcppForwarderRule[], index: number) {
			services.splice(index, 1);
		},
		// the services of the target station, or a seed for a new one prefilled with the station id
		transformReadValues(rules: OcppForwarderRule[]): OcppForwarderRule[] {
			const own = (Array.isArray(rules) ? rules : [])
				.filter((r) => r.stationId === this.targetStationId)
				.map(withMode);
			return own.length
				? own
				: [
						{
							stationId: this.targetStationId,
							upstreamUrl: "",
							mode: OCPP_FORWARDER_MODE.CONTROL,
						},
					];
		},
		// merge the edited services back into the complete set that gets persisted
		transformWriteValues(services: OcppForwarderRule[]): OcppForwarderRule[] {
			const list: OcppForwarderRule[] = [];
			let merged = false;
			for (const rule of this.rules) {
				if (rule.stationId !== this.targetStationId) {
					list.push({ ...rule });
				} else if (!merged) {
					list.push(...services);
					merged = true;
				}
			}
			if (!merged) {
				list.push(...services);
			}
			return list;
		},
		async removeRule() {
			this.removing = true;
			try {
				const list = this.rules.filter((r) => r.stationId !== this.targetStationId);
				const res = await api.post("/config/ocppforwarder", list, {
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
