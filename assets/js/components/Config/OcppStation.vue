<template>
	<TreeBranch data-testid="ocpp-station">
		<div class="tree-parent border rounded d-flex align-items-center gap-3 px-3 mb-2">
			<StatusIndicator
				class="flex-shrink-0"
				:variant="statusVariant"
				:tooltip="$t(`config.ocpp.status.${status}`)"
			/>
			<span class="text-truncate" :class="title ? 'fw-bold' : 'evcc-gray'">
				{{ titleLabel }}
			</span>
			<code class="small ms-auto text-truncate">{{ stationId }}</code>
		</div>
		<TreeItem v-for="forwarding in forwardings" :key="forwarding.index" class="mb-2">
			<OcppForwarding
				:host="forwarding.host"
				:mode="forwarding.mode"
				:state="forwarding.state"
				:error="forwarding.error"
				@edit="$emit('edit', forwarding.index)"
			/>
		</TreeItem>
		<TreeAction @click="$emit('edit')">
			{{ $t("config.ocpp.addForwarding") }}
		</TreeAction>
	</TreeBranch>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import OcppForwarding from "./OcppForwarding.vue";
import StatusIndicator from "./StatusIndicator.vue";
import TreeBranch from "../Helper/TreeBranch.vue";
import TreeItem from "../Helper/TreeItem.vue";
import TreeAction from "../Helper/TreeAction.vue";
import { OCPP_STATION_STATUS } from "@/types/evcc";
import type { OcppForwardingEntry } from "@/utils/ocpp";

export default defineComponent({
	name: "OcppStation",
	components: { OcppForwarding, StatusIndicator, TreeBranch, TreeItem, TreeAction },
	props: {
		stationId: { type: String, required: true },
		status: { type: String as PropType<OCPP_STATION_STATUS>, required: true },
		title: { type: String, default: undefined },
		forwardings: { type: Array as PropType<OcppForwardingEntry[]>, default: () => [] },
	},
	emits: ["edit"],
	computed: {
		titleLabel(): string {
			return this.title || this.$t("config.ocpp.unassigned");
		},
		statusVariant(): "success" | "warning" | "muted" {
			switch (this.status) {
				case OCPP_STATION_STATUS.CONNECTED:
					return "success";
				case OCPP_STATION_STATUS.CONFIGURED:
					return "warning";
				default:
					return "muted";
			}
		},
	},
});
</script>
