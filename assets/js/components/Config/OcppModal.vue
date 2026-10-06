<template>
	<GenericModal
		id="ocppModal"
		config-modal-name="ocpp"
		:title="$t('config.ocpp.title')"
		data-testid="ocpp-modal"
	>
		<div class="container">
			<!-- OCPP URL -->
			<div class="mb-3">
				<Markdown :markdown="$t('config.ocpp.urlHelp', { url: ocppUrlWithStationId })" />
			</div>
			<FormRow id="ocppModalServerUrl" :label="$t('config.ocpp.url')">
				<input
					id="ocppModalServerUrl"
					type="text"
					class="form-control border"
					:value="ocppUrl"
					readonly
				/>
			</FormRow>

			<hr class="my-4" />

			<!-- No chargers message -->
			<div v-if="entries.length === 0" class="text-muted">
				{{ $t("config.ocpp.noChargers") }}
			</div>

			<!-- Stations -->
			<div v-else>
				<h6 class="mb-3">{{ $t("config.ocpp.stations") }}</h6>
				<p class="text-muted small mb-3">{{ $t("config.ocpp.stationsHelp") }}</p>

				<ul class="list-unstyled d-flex flex-column gap-3 mb-0">
					<li v-for="entry in entries" :key="entry.id">
						<OcppStation
							:station-id="entry.id"
							:status="entry.status"
							:title="entry.title"
							:forwardings="entry.forwardings"
							@edit="editForwarding(entry.id, $event)"
						/>
						<OcppReportButton
							v-if="
								experimental &&
								reportEnabled &&
								loadpointId(entry.title) !== undefined &&
								!stationHeating[entry.id]
							"
							:loadpoint-id="loadpointId(entry.title)!"
							:rule="reportRule(entry.title)"
							:connected="reportConnected(entry.title)"
							:error="reportError(entry.title)"
						/>
					</li>
				</ul>
			</div>
		</div>
	</GenericModal>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import GenericModal from "../Helper/GenericModal.vue";
import FormRow from "./FormRow.vue";
import Markdown from "./Markdown.vue";
import OcppStation from "./OcppStation.vue";
import OcppReportButton from "./OcppReportButton.vue";
import type { Ocpp, OcppForwarder, OcppReportRule } from "@/types/evcc";
import { openModal } from "@/configModal";
import {
	getOcppUrl,
	getOcppUrlWithStationId,
	stationEntries,
	type OcppStationEntry,
} from "@/utils/ocpp";
import store from "@/store";

export default defineComponent({
	name: "OcppModal",
	components: {
		GenericModal,
		FormRow,
		Markdown,
		OcppStation,
		OcppReportButton,
	},
	props: {
		ocpp: {
			type: Object as PropType<Ocpp>,
			default: () => ({ config: { port: 0 }, status: { stations: [] } }),
		},
		forwarder: {
			type: Object as PropType<OcppForwarder>,
			default: () => ({ config: [], status: [] }),
		},
		stationTitles: {
			type: Object as PropType<Record<string, string>>,
			default: () => ({}),
		},
		stationHeating: {
			type: Object as PropType<Record<string, boolean>>,
			default: () => ({}),
		},
	},
	computed: {
		ocppUrl(): string {
			return getOcppUrl(this.ocpp);
		},
		ocppUrlWithStationId(): string {
			return getOcppUrlWithStationId(this.ocpp);
		},
		entries(): OcppStationEntry[] {
			return stationEntries(this.ocpp, this.forwarder, this.stationTitles);
		},
		experimental(): boolean {
			return !!store.state?.experimental;
		},
		reportEnabled(): boolean {
			return !!store.state?.ocppReportEnabled;
		},
	},
	methods: {
		// without an index a new forwarding is added
		editForwarding(station: string, id?: number) {
			openModal("ocppforwarder", { station, id });
		},
		loadpointId(title?: string): number | undefined {
			const index = (store.state?.loadpoints || []).findIndex((lp) => lp.title === title);
			return index >= 0 ? index : undefined;
		},
		reportRule(title?: string): OcppReportRule | undefined {
			const id = this.loadpointId(title);
			return (store.state?.ocppreport?.config || []).find((r) => r.loadpointId === id);
		},
		reportError(title?: string): string | undefined {
			const id = this.loadpointId(title);
			return (store.state?.ocppreport?.status || []).find((s) => s.loadpointId === id)?.error;
		},
		reportConnected(title?: string): boolean {
			const id = this.loadpointId(title);
			return !!(store.state?.ocppreport?.status || []).find((s) => s.loadpointId === id)
				?.upstreamConnected;
		},
	},
});
</script>

<style scoped>
.container {
	padding-right: 0;
	padding-left: 0;
}
</style>
