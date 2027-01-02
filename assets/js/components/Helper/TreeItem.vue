<template>
	<div class="tree-item" :class="{ 'tree-item--branch': branch }">
		<slot />
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";

export default defineComponent({
	name: "TreeItem",
	props: {
		// the item is a TreeBranch itself
		branch: Boolean,
	},
});
</script>
