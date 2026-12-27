<template>
	<div ref="root" class="treemap position-relative" data-testid="entity-treemap">
		<div
			v-for="tile in layout"
			:key="tile.key"
			v-tooltip="`${tile.name}: ${fmtTile(tile)}`"
			class="tile position-absolute d-flex flex-column justify-content-center align-items-center overflow-hidden text-center"
			:class="{
				'tile--label': tile.width >= 56 && tile.height >= 36,
				'tile--dim': selected && selected !== tile.key,
			}"
			role="button"
			tabindex="0"
			@click="$emit('select', tile.key)"
			@keydown.enter.prevent="$emit('select', tile.key)"
			@keydown.space.prevent="$emit('select', tile.key)"
			:style="{
				left: `${tile.x}px`,
				top: `${tile.y}px`,
				width: `${tile.width}px`,
				height: `${tile.height}px`,
				backgroundColor: tile.color,
				borderRadius: tile.radius,
			}"
		>
			<span class="fw-bold text-truncate mw-100 px-1">{{ tile.name }}</span>
			<span class="text-truncate mw-100 px-1">{{ fmtTile(tile) }}</span>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import formatter from "@/mixins/formatter";
import { CURRENCY } from "@/types/evcc";
import type { TreemapTile } from "./types";
import { squarify, type TreemapRect } from "./treemap";

// wide tiles read better than squares, phones get a taller map with squarer tiles
const ASPECT = 2;
const ASPECT_NARROW = 1.2;
const NARROW_WIDTH = 576;
const GAP = 2;
const RADIUS = 8;

// the entities' shares of the period, the largest first
export default defineComponent({
	name: "EntityTreemap",
	mixins: [formatter],
	props: {
		tiles: { type: Array as PropType<TreemapTile[]>, default: () => [] },
		selected: { type: String as PropType<string | null>, default: null },
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
		currencyMode: Boolean,
	},
	emits: ["select"],
	data() {
		return { width: 0, height: 0, observer: null as ResizeObserver | null };
	},
	computed: {
		sorted(): TreemapTile[] {
			return this.tiles
				.map((t) => ({
					...t,
					value: this.currencyMode ? Math.abs(t.cost ?? 0) : t.value,
				}))
				.filter((t) => t.value > 0)
				.sort((a, b) => b.value - a.value);
		},
		layout(): (TreemapTile & TreemapRect & { radius: string })[] {
			const rects = squarify(
				this.sorted.map((t) => t.value),
				this.width,
				this.height,
				this.width < NARROW_WIDTH ? ASPECT_NARROW : ASPECT
			);
			const eps = 0.5;
			return this.sorted.map((t, i) => {
				const r = rects[i] as TreemapRect;
				// round only the corners on the outside of the map
				const left = r.x < eps;
				const top = r.y < eps;
				const right = r.x + r.width > this.width - eps;
				const bottom = r.y + r.height > this.height - eps;
				const radius = [left && top, right && top, right && bottom, left && bottom]
					.map((outer) => (outer ? `${RADIUS}px` : "0"))
					.join(" ");
				return {
					...t,
					x: r.x + GAP / 2,
					y: r.y + GAP / 2,
					width: Math.max(0, r.width - GAP),
					height: Math.max(0, r.height - GAP),
					radius,
				};
			});
		},
	},
	mounted() {
		const root = this.$refs["root"] as HTMLElement;
		this.observer = new ResizeObserver(() => this.measure());
		this.observer.observe(root);
		this.measure();
	},
	beforeUnmount() {
		this.observer?.disconnect();
	},
	methods: {
		fmtTile(tile: TreemapTile): string {
			return this.currencyMode
				? this.fmtMoneyWithSymbol(tile.cost ?? 0, this.currency)
				: this.fmtKWh(tile.value);
		},
		measure() {
			const root = this.$refs["root"] as HTMLElement | undefined;
			if (!root) return;
			this.width = root.clientWidth;
			this.height = root.clientHeight;
		},
	},
});
</script>

<style scoped>
@import "../../../css/breakpoints.css";

/* as high as the bars, toggling and selecting do not move the page */
.treemap {
	height: 200px;
}
.tile {
	color: var(--bs-white);
	font-size: 12px;
	line-height: 1.3;
}
.tile--dim {
	opacity: 0.35;
}
.tile > span {
	visibility: hidden;
}
.tile--label > span {
	visibility: visible;
}
</style>
