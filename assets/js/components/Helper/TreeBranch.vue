<template>
	<div class="tree-branch position-relative">
		<slot />
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";

export default defineComponent({
	name: "TreeBranch",
});
</script>

<style>
/* unscoped: drag-and-drop rows take .tree-item directly, they must stay direct children of their list */
.tree-branch::before {
	content: "";
	position: absolute;
	left: 10px;
	/* starts below the parent row, ends at the trailing TreeAction */
	top: 42px;
	bottom: 16px;
	border-left: 1px solid var(--evcc-gray-25);
	pointer-events: none;
}
.tree-parent {
	min-height: 42px;
}
.tree-item {
	position: relative;
	margin-left: 22px;
}
.tree-item::after {
	content: "";
	position: absolute;
	left: -12px;
	top: 50%;
	width: 12px;
	border-top: 1px solid var(--evcc-gray-25);
	pointer-events: none;
}
.tree-item--branch::after {
	top: 21px;
}
.tree-action {
	min-height: 32px;
}
</style>
