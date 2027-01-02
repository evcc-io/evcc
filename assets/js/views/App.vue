<template>
	<div class="app">
		<router-view
			v-if="showRoutes"
			:notifications="notifications"
			:offline="offline"
		></router-view>

		<BottomTabBar v-bind="bottomTabBarProps" />

		<GlobalSettingsModal v-bind="globalSettingsProps" />
		<VehicleSettingsModal :vehicles="vehicleList" :loadpoints="state.uiLoadpoints" />
		<AboutModal v-bind="aboutModalProps" />
		<HelpModal :custom-email="custom.email" />
		<LoginModal v-bind="loginModalProps" />
		<OfflineIndicator v-bind="offlineIndicatorProps" />
	</div>
</template>

<script lang="ts">
import store from "../store";
import BottomTabBar from "../components/BottomTabs/Bar.vue";
import GlobalSettingsModal from "../components/GlobalSettings/GlobalSettingsModal.vue";
import VehicleSettingsModal from "../components/Vehicles/SettingsModal.vue";
import OfflineIndicator from "../components/Footer/OfflineIndicator.vue";
import LoginModal from "../components/Auth/LoginModal.vue";
import AboutModal from "../components/AboutModal.vue";
import HelpModal from "../components/HelpModal.vue";
import collector from "../mixins/collector";
import vehicleList from "@/utils/vehicleList";
import { wizardPending } from "@/onboarding";
import { defineComponent } from "vue";
import { setTimeZone, timeZoneMissing } from "@/utils/time";

// assume offline if no data received for 5 minutes, or 15 seconds on first connect
let lastDataReceived = new Date();
let dataReceived = false;
const maxDataAge = 60 * 1000 * 5;
const maxFirstDataAge = 15 * 1000;
setInterval(() => {
	const maxAge = dataReceived ? maxDataAge : maxFirstDataAge;
	if (new Date().getTime() - lastDataReceived.getTime() > maxAge) {
		console.log("no data received, assume we are offline");
		window.app.setOffline();
	}
}, 1000);

export default defineComponent({
	name: "App",
	components: {
		AboutModal,
		BottomTabBar,
		GlobalSettingsModal,
		VehicleSettingsModal,
		HelpModal,
		LoginModal,
		OfflineIndicator,
	},
	mixins: [collector],
	props: {
		notifications: Array,
		offline: Boolean,
	},
	data: () => {
		return {
			reconnectTimeout: null as number | null,
			reconnectAttempts: 0,
			ws: null as WebSocket | null,
			authNotConfigured: false,
			currentVersion: undefined as string | undefined,
		};
	},
	head() {
		return { title: "...", titleTemplate: `%s | ${window.evcc?.customBrand || "evcc"}` };
	},
	computed: {
		version() {
			return store.state.version;
		},
		timezone() {
			return store.state.timezone;
		},
		custom() {
			return {
				logo: window.evcc?.customLogo ?? false,
				brand: window.evcc?.customBrand ?? "",
				website: window.evcc?.customWebsite ?? "",
				email: window.evcc?.customEmail ?? "",
				phone: window.evcc?.customPhone ?? "",
				extTitle: window.evcc?.customExtTitle ?? "",
			};
		},
		showRoutes() {
			return this.state.startupCompleted;
		},
		state() {
			const { state, uiLoadpoints } = store;
			return { ...state, uiLoadpoints: uiLoadpoints.value };
		},
		vehicleList() {
			return vehicleList(this.state.vehicles);
		},
		globalSettingsProps() {
			return this.collectProps(GlobalSettingsModal, this.state);
		},
		offlineIndicatorProps() {
			return this.collectProps(OfflineIndicator, this.state);
		},
		loginModalProps() {
			return this.collectProps(LoginModal, this.state);
		},
		aboutModalProps() {
			return {
				installed: window.evcc?.version,
				commit: window.evcc?.commit,
				customLogo: this.custom.logo,
				customBrand: this.custom.brand,
				customWebsite: this.custom.website,
				customEmail: this.custom.email,
				customPhone: this.custom.phone,
				...this.collectProps(AboutModal, this.state),
			};
		},
		bottomTabBarProps() {
			return {
				installed: window.evcc?.version,
				customBrand: this.custom.brand,
				customExtTitle: this.custom.extTitle,
				wizardPending: wizardPending(),
				timezoneMissing: timeZoneMissing(
					this.state.timezoneConfigured,
					this.state.timezone
				),
				...this.collectProps(BottomTabBar, this.state),
			};
		},
	},
	watch: {
		timezone: {
			immediate: true,
			handler(timezone?: string) {
				// unknown while offline, keep the last one. Empty: the server has no name, use the browser's
				if (timezone !== undefined) setTimeZone(timezone);
			},
		},
		version(now) {
			if (!now) return;

			if (!this.currentVersion) {
				this.currentVersion = now;
				return;
			}

			if (now !== this.currentVersion) {
				console.log("new version detected. reloading browser", {
					now,
					prev: this.currentVersion,
				});
				this.reload();
			}
		},
		offline(offline) {
			store.offline(offline);
			if (offline) {
				this.reconnect();
			}
		},
	},
	mounted() {
		this.connect();
		document.addEventListener("visibilitychange", this.pageVisibilityChanged, false);
		window.addEventListener("pageshow", this.pageShowHandler);
	},
	unmounted() {
		this.disconnect();
		this.clearReconnectTimeout();
		document.removeEventListener("visibilitychange", this.pageVisibilityChanged, false);
		window.removeEventListener("pageshow", this.pageShowHandler);
	},
	methods: {
		clearReconnectTimeout() {
			if (this.reconnectTimeout) {
				window.clearTimeout(this.reconnectTimeout);
			}
		},
		pageShowHandler(event: PageTransitionEvent) {
			if (event.persisted) {
				this.clearReconnectTimeout();
				this.disconnect();
				this.connect();
			}
		},
		pageVisibilityChanged() {
			// disconnect in any case to ensure fresh connection
			this.clearReconnectTimeout();
			this.disconnect();
			if (!document.hidden) {
				this.connect();
			}
		},
		reconnect() {
			this.clearReconnectTimeout();
			// quick first retry, then back off
			const delay = this.reconnectAttempts === 0 ? 250 : 2500;
			this.reconnectTimeout = window.setTimeout(() => {
				this.reconnectAttempts++;
				this.disconnect();
				this.connect();
			}, delay);
		},
		disconnect() {
			if (this.ws) {
				this.ws.onerror = null;
				this.ws.onopen = null;
				this.ws.onclose = null;
				this.ws.onmessage = null;
				this.ws.close();
				this.ws = null;
			}
		},
		connect() {
			console.log("websocket connect");
			const supportsWebSockets = "WebSocket" in window;
			if (!supportsWebSockets) {
				window.app.raise({
					message: "Web sockets not supported. Please upgrade your browser.",
				});
				return;
			}

			if (this.ws) {
				console.log("websocket already connected");
				return;
			}

			const loc = new URL("ws", window.location.href);
			loc.protocol = window.location.protocol === "https:" ? "wss:" : "ws:";

			this.ws = new WebSocket(loc.href);
			let receivedData = false;
			this.ws.onerror = () => {
				console.log({ message: "Websocket error. Trying to reconnect." });
				this.ws?.close();
			};
			// proxies like Home Assistant ingress accept the socket before reaching evcc, wait for data
			this.ws.onopen = () => {
				console.log("websocket connected");
			};
			this.ws.onclose = () => {
				window.app.setOffline();
				this.reconnect();
			};
			this.ws.onmessage = (evt) => {
				try {
					const msg = JSON.parse(evt.data);
					if (msg.startupCompleted) {
						store.reset();
					}
					store.update(msg);
					lastDataReceived = new Date();
					dataReceived = true;
					if (!receivedData) {
						receivedData = true;
						this.reconnectAttempts = 0;
						window.app.setOnline();
					}
				} catch (error) {
					const e = error as Error;
					window.app.raise({
						message: `Failed to parse web socket data: ${e.message} [${evt.data}]`,
					});
				}
			};
		},
		reload() {
			window.location.reload();
		},
	},
});
</script>
<style scoped>
.app {
	min-height: 100vh;
	min-height: 100dvh;
}
</style>
