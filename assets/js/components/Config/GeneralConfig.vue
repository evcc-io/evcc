<template>
	<div class="group round-box p-4">
		<GeneralConfigEntry
			test-id="generalconfig-site"
			:label="$t('config.general.site')"
			:text="siteStatus"
			:badge-class="siteBadgeClass"
			:badge-title="$t('config.site.timezone.notice')"
			@edit="openModal('site')"
		/>
		<SiteModal
			:timezone="timezone"
			:timezone-configured="timezoneConfigured"
			@changed="$emit('site-changed')"
		/>

		<GeneralConfigEntry
			test-id="generalconfig-security"
			:label="$t('config.security.title')"
			:text="$t(`config.general.${authDisabled ? 'off' : 'on'}`)"
			@edit="openModal('security')"
		/>

		<GeneralConfigEntry
			test-id="generalconfig-telemetry"
			:label="$t('config.general.telemetry')"
			:text="$t(`config.general.${telemetryEnabled ? 'on' : 'off'}`)"
			@edit="openModal('telemetry')"
		/>

		<GeneralConfigEntry
			test-id="generalconfig-experimental"
			:label="$t('config.general.experimental')"
			:text="$t(`config.general.${experimental ? 'on' : 'off'}`)"
			@edit="openModal('experimental')"
		/>

		<GeneralConfigEntry
			test-id="generalconfig-sponsoring"
			:label="$t('config.sponsor.title')"
			:text="sponsorStatus.title"
			:text-class="sponsorStatus.textClass"
			:badge-class="sponsorStatus.badgeClass"
			@edit="openModal('sponsor')"
		/>

		<GeneralConfigEntry
			test-id="generalconfig-network"
			:label="$t('config.network.title')"
			:text="networkStatus"
			@edit="openModal('network')"
		/>

		<GeneralConfigEntry
			test-id="generalconfig-control"
			:label="$t('config.control.title')"
			:text="controlStatus"
			@edit="openModal('control')"
		/>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import SiteModal from "./SiteModal.vue";
import GeneralConfigEntry from "./GeneralConfigEntry.vue";
import { openModal } from "@/configModal";
import store from "@/store";
import formatter from "@/mixins/formatter";
import { timeZoneMissing } from "@/utils/time";

export default defineComponent({
	name: "GeneralConfig",
	components: { SiteModal, GeneralConfigEntry },
	mixins: [formatter],
	props: {
		sponsorError: Boolean,
		experimental: Boolean,
		// time zone in use and the saved one
		timezone: String,
		timezoneConfigured: String,
	},
	emits: ["site-changed"],
	computed: {
		authDisabled() {
			return store.state?.authDisabled === true;
		},
		siteStatus() {
			return store.state?.siteTitle || "---";
		},
		siteBadgeClass() {
			return timeZoneMissing(this.timezoneConfigured, this.timezone) ? "bg-warning" : "";
		},
		telemetryEnabled() {
			return store.state?.telemetry === true;
		},
		networkStatus() {
			return `${store.state?.network?.port ?? ""}`;
		},
		controlStatus() {
			const sec = store.state?.interval;
			return sec ? this.fmtDuration(sec) : "";
		},
		sponsorStatus() {
			const sponsor = store.state?.sponsor;
			const name = sponsor?.status?.name;
			const expiresSoon = sponsor?.status?.expiresSoon;
			let textClass = "";
			let badgeClass = "";
			let title = name;
			if (name) {
				if (expiresSoon) {
					textClass = "text-warning";
					badgeClass = "bg-warning";
				} else {
					badgeClass = "bg-primary";
				}
			} else {
				title = "---";
			}

			if (this.sponsorError) {
				textClass = "text-danger";
				badgeClass = "bg-danger";
				title = this.$t("config.sponsor.invalid");
			}

			return { title, expiresSoon, textClass, badgeClass };
		},
	},
	methods: {
		openModal,
	},
});
</script>

<style scoped>
.group {
	display: grid;
	grid-template-columns: repeat(auto-fill, minmax(225px, 1fr));
	grid-gap: 2rem 5rem;
	margin-bottom: 5rem;
	align-items: start;
}
.wip {
	opacity: 0.2;
}
</style>
