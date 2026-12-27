<template>
	<TreeItem class="tree-action d-flex align-items-stretch">
		<button
			type="button"
			class="d-flex btn btn-sm btn-outline-secondary border-0 align-items-center gap-2 evcc-gray"
			v-bind="$attrs"
			@click="$emit('click')"
		>
			<AddIcon :size="ICON_SIZE.XS" class="flex-shrink-0" />
			<slot />
		</button>
	</TreeItem>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import TreeItem from "./TreeItem.vue";
import AddIcon from "../MaterialIcon/Add.vue";
import { ICON_SIZE } from "@/types/evcc";

export default defineComponent({
	name: "TreeAction",
	components: { TreeItem, AddIcon },
	inheritAttrs: false,
	emits: ["click"],
	data() {
		return { ICON_SIZE };
	},
});
</script>
