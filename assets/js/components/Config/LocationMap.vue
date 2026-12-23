<template>
	<div class="map rounded position-relative overflow-hidden" role="img" :aria-label="label">
		<div class="center position-absolute top-50 start-50">
			<img
				v-for="tile in tiles"
				:key="tile.url"
				:src="tile.url"
				class="tile position-absolute"
				:style="{ left: `${tile.left}px`, top: `${tile.top}px` }"
				alt=""
				draggable="false"
			/>
			<svg
				class="marker position-absolute"
				:width="size"
				:height="size"
				:style="{ left: `${-size / 2}px`, top: `${-size / 2}px` }"
				aria-hidden="true"
			>
				<circle class="radius" :cx="size / 2" :cy="size / 2" :r="radius" />
				<circle class="pin" :cx="size / 2" :cy="size / 2" r="6" />
			</svg>
		</div>
		<a
			class="attribution position-absolute bottom-0 end-0 px-2 small"
			href="https://www.openstreetmap.org/copyright"
			target="_blank"
			rel="noopener"
		>
			{{ attribution }}
		</a>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import { mapScale, mapTiles, OSM_ATTRIBUTION, SITE_RADIUS, type MapTile } from "@/utils/location";

const ZOOM = 17;

export default defineComponent({
	name: "LocationMap",
	props: {
		lat: { type: Number, required: true },
		lon: { type: Number, required: true },
		label: String,
	},
	data() {
		return { attribution: OSM_ATTRIBUTION };
	},
	computed: {
		tiles(): MapTile[] {
			return mapTiles({ lat: this.lat, lon: this.lon }, ZOOM);
		},
		radius(): number {
			return SITE_RADIUS * mapScale(this.lat, ZOOM);
		},
		size(): number {
			return Math.ceil(this.radius * 2) + 4;
		},
	},
});
</script>

<style scoped>
.map {
	height: 20rem;
	background-color: var(--evcc-gray-25);
}
.center {
	width: 0;
	height: 0;
}
.tile {
	width: 256px;
	height: 256px;
	max-width: none;
	user-select: none;
}
.radius {
	fill: var(--evcc-dark-green);
	fill-opacity: 0.15;
	stroke: var(--evcc-darker-green);
	stroke-width: 2;
}
.pin {
	fill: var(--evcc-darker-green);
	stroke: var(--bs-white);
	stroke-width: 3;
}
.attribution {
	background-color: rgba(255, 255, 255, 0.85);
	color: var(--bs-gray-dark);
}
</style>
