<template>
	<div
		class="root"
		:class="{
			'round-box': !unconfigured,
			'round-box--error': error,
			'round-box--warning': warning,
			'root--unconfigured': unconfigured,
			'root--with-tags': $slots['tags'],
		}"
	>
		<div class="d-flex align-items-center" :class="{ 'mb-2': $slots['tags'] }">
			<div class="icon me-2">
				<slot name="icon" />
			</div>
			<strong
				class="flex-grow-1 text-nowrap text-truncate"
				data-bs-toggle="tooltip"
				:title="name"
				>{{ title }}</strong
			>
			<DeviceCardEditIcon
				:editable="editable"
				:noEditButton="noEditButton || unavailable"
				:badge="badge"
				@edit="$emit('edit')"
			/>
		</div>
		<template v-if="disabled || unavailable">
			<hr class="mt-3 mb-0 divide" />
			<div class="disabled-region">
				<span v-if="unavailable" class="text-muted" data-testid="device-disabled">
					{{ $t("config.general.disabled") }}
				</span>
				<button
					v-else
					type="button"
					class="btn btn-sm btn-pill px-3"
					:aria-label="$t('config.general.enable')"
					data-testid="device-disabled"
					@click.stop="$emit('enable')"
				>
					{{ $t("config.general.disabled") }}
				</button>
			</div>
		</template>
		<div v-else-if="$slots['tags']" ref="tagsContainer" :style="tagsStyle">
			<hr class="my-3 divide" :class="{ 'border-warning': banner }" />
			<div
				v-if="banner"
				class="limit-stripe banner fw-bold text-center text-warning"
				data-testid="device-banner"
			>
				{{ banner }}
			</div>
			<div ref="tagsContent">
				<slot name="tags" />
			</div>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import DeviceCardEditIcon from "./DeviceCardEditIcon.vue";
import settings from "../../settings";

export default defineComponent({
	name: "DeviceCard",
	components: { DeviceCardEditIcon },
	props: {
		name: String,
		id: String,
		title: String,
		editable: Boolean,
		error: Boolean,
		unconfigured: Boolean,
		warning: Boolean,
		noEditButton: Boolean,
		badge: Boolean,
		disabled: Boolean,
		/* disabled, can't be enabled in the ui */
		unavailable: Boolean,
		banner: String,
	},
	emits: ["edit", "enable"],
	data() {
		return {
			tagsMinHeight: null as number | null,
			resizeObserver: null as ResizeObserver | null,
		};
	},
	computed: {
		tagsStyle() {
			return this.tagsMinHeight ? { minHeight: `${this.tagsMinHeight}px` } : undefined;
		},
	},
	watch: {
		id: "observeTagHeight",
	},
	mounted() {
		this.observeTagHeight();
	},
	methods: {
		async observeTagHeight() {
			this.resizeObserver?.disconnect();
			this.resizeObserver = null;
			const id = this.id;
			const cached = id ? settings.cardHeights[id] : 0;
			this.tagsMinHeight = cached > 0 ? cached : null;
			if (!id) return;

			// Hold cached min-height until async data fills the space.
			await this.$nextTick();
			if (this.id !== id || this.resizeObserver) return;
			const el = this.$refs["tagsContainer"];
			const content = this.$refs["tagsContent"];
			if (!(el instanceof HTMLElement) || !(content instanceof HTMLElement)) return;

			const observer = new ResizeObserver(() => {
				if (
					this.resizeObserver !== observer ||
					this.id !== id ||
					content.offsetHeight <= 10
				) {
					return;
				}
				el.style.minHeight = "";
				settings.cardHeights[id] = Math.round(el.getBoundingClientRect().height);
				this.tagsMinHeight = null;
				observer.disconnect();
				this.resizeObserver = null;
			});
			this.resizeObserver = observer;
			observer.observe(content);
		},
	},
	unmounted() {
		this.resizeObserver?.disconnect();
	},
});
</script>

<style scoped>
.root {
	display: flex;
	flex-direction: column;
	list-style-type: none;
	border-radius: 1rem;
	padding: 1rem 1.5rem;
}
.root--with-tags {
	min-height: 8rem;
}
.root--unconfigured {
	background: none;
	border: 1px solid var(--evcc-gray-50);
	transition: border-color var(--evcc-transition-fast) linear;
	order: 1; /* unconfigured tiles at the end of the list */
}
.root--unconfigured:hover {
	border-color: var(--evcc-default-text);
}
.root--unconfigured :deep(.value),
.root--unconfigured :deep(.label) {
	color: var(--evcc-gray) !important;
	font-weight: normal !important;
}
.disabled-region {
	flex: 1;
	margin: 0 -1.5rem -1rem;
	padding: 1.25rem 1.5rem;
	min-height: 5rem;
	display: flex;
	align-items: center;
	justify-content: center;
	border-radius: 0 0 1rem 1rem;
	background-image: repeating-linear-gradient(
		-45deg,
		transparent 0,
		transparent 10px,
		var(--evcc-gray-25) 10px,
		var(--evcc-gray-25) 20px
	);
}
.icon:empty {
	display: none;
}
.divide {
	margin-left: -1.5rem;
	margin-right: -1.5rem;
}
/* bleed edge-to-edge over the card padding, flush below the divider */
.banner {
	margin: -1rem -1.5rem 1rem;
	padding: 0.5rem 1.5rem;
}
/* animated throttle stripe, echoes the charging bar */
.limit-stripe {
	background-color: color-mix(in srgb, var(--evcc-orange) 9%, transparent);
	background-image: repeating-linear-gradient(
		-45deg,
		color-mix(in srgb, var(--evcc-orange) 20%, transparent) 0 8px,
		transparent 8px 20px
	);
	background-size: 28.28px 28.28px;
}

@media (prefers-reduced-motion: no-preference) {
	.limit-stripe {
		animation: limit-stripe-move 1.5s linear infinite;
	}
}

@keyframes limit-stripe-move {
	to {
		background-position: 28.28px 0;
	}
}
</style>
