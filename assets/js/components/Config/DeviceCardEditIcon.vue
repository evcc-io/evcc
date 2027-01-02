<template>
	<button
		ref="tooltip"
		type="button"
		class="btn btn-sm position-relative border-0 p-2 edit-button"
		:class="[
			danger ? 'btn-outline-danger' : 'btn-outline-secondary',
			{ 'opacity-25': !editable, invisible: noEditButton },
		]"
		data-bs-toggle="tooltip"
		data-bs-html="true"
		:title="tooltipTitle"
		:aria-label="editable ? $t('config.main.edit') : undefined"
		:disabled="!editable || noEditButton"
		@click="edit"
	>
		<span
			v-if="badge"
			class="position-absolute top-0 start-100 translate-middle p-2 rounded-circle bg-warning"
		>
			<span class="visually-hidden">{{ $t("general.warning") }}</span>
		</span>
		<shopicon-regular-adjust size="s"></shopicon-regular-adjust>
	</button>
</template>

<script lang="ts">
import "@h2d2/shopicons/es/regular/adjust";
import { defineComponent } from "vue";
import Tooltip from "bootstrap/js/dist/tooltip";

export default defineComponent({
	name: "DeviceCardEditIcon",
	props: {
		editable: Boolean,
		noEditButton: Boolean,
		badge: Boolean,
		danger: Boolean,
	},
	emits: ["edit"],
	data() {
		return {
			tooltip: null as Tooltip | null,
		};
	},
	computed: {
		tooltipTitle() {
			if (!this.editable) {
				return `<div class="text-start mt-1">${this.$t("config.general.fromYamlHint")}</div>`;
			}
			return "";
		},
	},
	watch: {
		tooltipTitle() {
			this.initTooltip();
		},
	},
	mounted() {
		this.initTooltip();
	},
	methods: {
		edit() {
			if (this.editable) {
				this.tooltip?.hide();
				this.$emit("edit");
			}
		},
		initTooltip() {
			this.$nextTick(() => {
				this.tooltip?.dispose();
				const element = this.$refs["tooltip"] as HTMLButtonElement | undefined;
				if (element && this.tooltipTitle) {
					this.tooltip = new Tooltip(element);
				}
			});
		},
	},
});
</script>

<style scoped>
.edit-button {
	/* transparent button, right align icon */
	margin-right: -0.5rem;
}
button:disabled {
	pointer-events: auto;
}
</style>
