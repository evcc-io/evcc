<template>
	<div
		class="d-flex justify-content-between flex-wrap align-items-center gap-2"
		:data-testid="testId"
	>
		<strong class="text-truncate d-flex align-items-center">{{ label }}</strong>
		<div class="d-flex align-items-center text-truncate">
			<div
				class="text-truncate align-items-center flex-grow-1 flex-shrink-1 text-end"
				:class="textClass"
			>
				<span
					v-if="badgeClass"
					class="d-inline-block me-1 p-1 rounded-circle"
					:class="badgeClass"
					:role="badgeRole"
					:title="badgeTitle"
					:aria-label="badgeTitle"
				></span>
				{{ text }}
			</div>
			<button
				class="btn btn-link flex-shrink-0"
				style="margin-right: -1rem; color: var(--evcc-text-default)"
				type="button"
				:title="$t('config.main.edit')"
				tabindex="0"
				@click.prevent="$emit('edit')"
			>
				<EditIcon :size="iconSize" />
			</button>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import EditIcon from "../MaterialIcon/Edit.vue";
import { ICON_SIZE } from "@/types/evcc";

export default defineComponent({
	name: "GeneralConfigEntry",
	components: { EditIcon },
	props: {
		testId: { type: String, required: true },
		label: { type: String, required: true },
		text: { type: String, default: "---" },
		textClass: { type: String, default: "" },
		badgeClass: { type: String, default: "" },
		badgeTitle: String,
	},
	emits: ["edit"],
	computed: {
		iconSize() {
			return ICON_SIZE.XS;
		},
		badgeRole() {
			return this.badgeTitle ? "img" : undefined;
		},
	},
});
</script>
