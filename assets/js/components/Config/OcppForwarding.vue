<template>
	<button
		type="button"
		class="btn-reset w-100 border rounded px-3 py-2 d-flex align-items-center gap-3 text-start"
		data-testid="ocpp-forwarding"
		@click="$emit('edit')"
	>
		<StatusIndicator class="flex-shrink-0" :variant="statusVariant" :tooltip="statusTooltip" />
		<span class="text-truncate">
			{{ $t(`config.ocppforwarder.mode.${mode}`) }}:
			<code class="small">{{ host }}</code>
		</span>
		<shopicon-regular-adjust size="s" class="ms-auto flex-shrink-0"></shopicon-regular-adjust>
	</button>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import "@h2d2/shopicons/es/regular/adjust";
import StatusIndicator from "./StatusIndicator.vue";
import type { OCPP_FORWARDER_MODE } from "@/types/evcc";
import type { OcppForwardingState } from "@/utils/ocpp";

export default defineComponent({
	name: "OcppForwarding",
	components: { StatusIndicator },
	props: {
		host: { type: String, required: true },
		mode: { type: String as PropType<OCPP_FORWARDER_MODE>, required: true },
		state: { type: String as PropType<OcppForwardingState>, required: true },
		error: { type: String, default: undefined },
	},
	emits: ["edit"],
	computed: {
		statusTooltip(): string {
			return this.error || this.$t(`config.ocpp.forwardingStatus.${this.state}`);
		},
		statusVariant(): "success" | "danger" | "muted" {
			if (this.error) return "danger";
			return this.state === "connected" ? "success" : "muted";
		},
	},
});
</script>
