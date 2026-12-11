<template>
	<Item
		:active="active"
		:label="$t('tabBar.more')"
		:badge="showRootBadge ? badgeClass : undefined"
		data-testid="tab-more"
		role="button"
		@click="toggleMenu"
	>
		<MoreIcon class="tab-icon d-block" />
		<template #menu>
			<MoreMenu
				:open="open"
				:vehicles="vehicles"
				:auth-providers="authProviders"
				:sponsor="sponsor"
				:fatal="fatal"
				:experimental="experimental"
				:hide-sessions="hideSessions"
				:auth-disabled="authDisabled"
				:optimizer="optimizer"
				:installed="installed"
				:available-version="availableVersion"
				:custom-brand="customBrand"
				:custom-ext-title="customExtTitle"
				:timezone-missing="timezoneMissing"
				@close="open = false"
			/>
		</template>
	</Item>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import Item from "./Item.vue";
import MoreIcon from "../MaterialIcon/More.vue";
import MoreMenu from "./MoreMenu.vue";
import { isUserConfigError } from "@/utils/fatal";
import { isNewVersionAvailable, isNewVersionUnacknowledged } from "@/utils/version";
import settings from "@/settings";
import type { FatalError, Sponsor, AuthProviders, Vehicle } from "@/types/evcc";

export default defineComponent({
	name: "MoreItem",
	components: { Item, MoreIcon, MoreMenu },
	props: {
		active: Boolean,
		vehicles: { type: Object as PropType<Record<string, Vehicle>>, default: () => ({}) },
		authProviders: { type: Object as PropType<AuthProviders>, default: () => ({}) },
		sponsor: { type: Object as PropType<Sponsor>, default: () => ({}) },
		fatal: { type: Array as PropType<FatalError[]>, default: () => [] },
		experimental: Boolean,
		hideSessions: Boolean,
		authDisabled: Boolean,
		optimizer: Boolean,
		installed: String,
		availableVersion: String,
		customBrand: String,
		customExtTitle: String,
		timezoneMissing: Boolean,
	},
	data() {
		return { open: false };
	},
	computed: {
		providers() {
			return Object.entries(this.authProviders)
				.filter(([, provider]) => !provider.authenticated)
				.map(([title, { authenticated, id }]) => ({
					title,
					authenticated,
					id,
				}));
		},
		authorizationRequired() {
			return this.providers.length > 0;
		},
		sponsorExpires(): boolean {
			return !!this.sponsor?.status?.expiresSoon;
		},
		showConfigBadge() {
			return this.sponsorExpires || isUserConfigError(this.fatal) || this.timezoneMissing;
		},
		newVersionAvailable() {
			return isNewVersionAvailable(this.installed, this.availableVersion);
		},
		showVersionBadge() {
			return isNewVersionUnacknowledged(
				this.installed,
				this.availableVersion,
				settings.lastAcknowledgedVersion
			);
		},
		showRootBadge() {
			return this.authorizationRequired || this.showConfigBadge || this.showVersionBadge;
		},
		badgeClass() {
			if (this.fatal.length > 0) {
				return "bg-danger";
			}
			if (this.authorizationRequired || this.showConfigBadge) {
				return "bg-warning";
			}
			return "bg-darker-green";
		},
	},
	mounted() {
		document.addEventListener("click", this.closeOnClickOutside, true);
	},
	unmounted() {
		document.removeEventListener("click", this.closeOnClickOutside, true);
	},
	methods: {
		toggleMenu() {
			this.open = !this.open;
		},
		// the tab item wraps both toggle and menu, clicks inside are handled by them
		closeOnClickOutside(e: MouseEvent) {
			if (this.open && !this.$el.contains(e.target as Node)) {
				this.open = false;
			}
		},
	},
});
</script>
