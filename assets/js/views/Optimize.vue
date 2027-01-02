<template>
	<div
		class="container px-4 safe-area-inset d-flex flex-column"
		:class="{ 'empty-container': !hasResult }"
	>
		<TopHeader title="Optimize Debug 🧪" />
		<OptimizerModal :is-sponsor="isSponsor" :self-hosted="optimizerSelfHosted" />
		<div v-if="!optimizer" class="flex-grow-1 d-flex">
			<div class="empty-box d-flex flex-column p-5">
				<p class="text-muted mb-4">The optimizer is disabled.</p>
				<button type="button" class="btn btn-outline-secondary" @click="openOptimizerModal">
					Open settings
				</button>
			</div>
		</div>
		<div v-else-if="!evopt" class="flex-grow-1 d-flex" data-testid="optimize-empty">
			<div class="empty-box d-flex flex-column p-5">
				<p class="text-muted">
					The optimizer is enabled and collecting data. For new installations this can
					take up to 24 hours.
				</p>
				<p class="text-muted mb-4">
					If nothing shows up after that, the logs may tell why.
				</p>
				<router-link
					:to="{ path: '/log', query: { q: 'optimizer' } }"
					class="btn btn-outline-primary"
				>
					Check logs
				</router-link>
			</div>
		</div>
		<Card v-else edge-to-edge class="box-pull-out mt-4 mb-4">
			<SelectGroup
				v-if="compareEvopt"
				id="optimizerBackend"
				class="mb-4"
				:options="backendOptions"
				:model-value="evopt.backend"
				@update:model-value="setBackend"
			/>
			<OptimizeHeader
				:updated="evopt?.updated"
				:status="evopt?.res?.status"
				:net-cost="netCost"
				:horizon-hours="horizonHours"
				:currency="currency"
				:charging-strategies="chargingStrategies"
				:selected-strategy="optimizerChargingStrategy"
				:pending="pending"
				@optimize="optimizeNow"
				@change-strategy="changeChargingStrategy"
			/>
			<AutomaticModeStrip :automatic="optimizerAutomatic" @change="openOptimizerModal" />
		</Card>
		<div v-if="hasResult && evopt" class="row">
			<main class="col-12">
				<div>
					<h2 class="mt-2 mb-4">Optimizer Plan</h2>

					<Card label="Charging Plan" edge-to-edge class="box-pull-out mb-4">
						<ChargeChart
							:evopt="evopt"
							:battery-details="evopt.details.batteryDetails"
							:demand-details="demandDetails"
							:demand-colors="demandColors"
							:timestamp="evopt.details.timestamp[0]"
							:battery-colors="batteryColors"
							:device-colors="deviceColors"
							:hover-x="hoverX"
							@hover="setHoverX"
						/>

						<div class="divider border-top my-4"></div>
						<PriceChart
							:evopt="evopt"
							:timestamp="evopt.details.timestamp[0]"
							:currency="currency"
							:hover-x="hoverX"
							@hover="setHoverX"
						/>

						<template v-if="socEntries.length">
							<div class="divider border-top my-4"></div>
							<SocChart
								:evopt="evopt"
								:entries="socEntries"
								:timestamp="evopt.details.timestamp[0]"
								:hover-x="hoverX"
								@hover="setHoverX"
							/>
						</template>
					</Card>

					<!-- a new explanation remounts the card, which starts a new vote -->
					<PlanExplanation
						v-if="evopt.hosted"
						:key="explained?.created"
						class="mb-4"
						:sponsor="isSponsor"
						:explained="explained"
						:plan="evopt?.updated"
						:explaining="explaining"
						:error="explainError"
						@explain="explainPlan"
					/>

					<Card
						title="Battery Inputs"
						:subtitle="batteryEfficiencySubtitle"
						edge-to-edge
						class="box-pull-out mb-4"
					>
						<BatteryConfigurationTable
							:batteries="evopt.req.batteries"
							:battery-details="evopt.details.batteryDetails"
							:battery-colors="batteryColors"
							:currency="currency"
							:eta-c="evopt.req.eta_c"
							:eta-d="evopt.req.eta_d"
						/>
					</Card>

					<Card
						title="Timeline"
						:subtitle="timeSeriesSubtitle"
						edge-to-edge
						class="box-pull-out mb-4"
					>
						<TimeSeriesDataTable
							:evopt="evopt"
							:battery-details="evopt.details.batteryDetails"
							:demand-details="demandDetails"
							:demand-colors="demandColors"
							:timestamps="evopt.details.timestamp"
							:currency="currency"
							:battery-colors="batteryColors"
						/>
					</Card>

					<h2 class="section-title mb-4">Raw Data</h2>

					<Card title="Request" edge-to-edge class="box-pull-out mb-4">
						<div class="position-relative">
							<pre
								class="p-3 overflow-auto"
								style="background-color: var(--evcc-gray-10)"
								>{{ formattedRequest }}</pre>
							<CopyButton :content="formattedRequest" />
						</div>
					</Card>

					<Card title="Response" edge-to-edge class="box-pull-out mb-4">
						<div class="position-relative">
							<pre
								class="p-3 overflow-auto"
								style="background-color: var(--evcc-gray-10)"
								>{{ formattedResponse }}</pre>
							<CopyButton :content="formattedResponse" />
						</div>
					</Card>
				</div>
			</main>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import Header from "../components/Top/Header.vue";
import Card from "../components/Helper/Card.vue";
import SelectGroup from "../components/Helper/SelectGroup.vue";
import OptimizeHeader from "../components/Optimize/OptimizeHeader.vue";
import AutomaticModeStrip from "../components/Optimize/AutomaticModeStrip.vue";
import OptimizerModal from "../components/Config/OptimizerModal.vue";
import Modal from "bootstrap/js/dist/modal";
import {
	isLoggedIn,
	openLoginModal,
	statusUnknown,
	updateAuthStatus,
} from "../components/Auth/auth";
import BatteryConfigurationTable from "../components/Optimize/BatteryConfigurationTable.vue";
import SocChart, { type SocChartEntry } from "../components/Optimize/SocChart.vue";
import ChargeChart from "../components/Optimize/ChargeChart.vue";
import PriceChart from "../components/Optimize/PriceChart.vue";
import TimeSeriesDataTable from "../components/Optimize/TimeSeriesDataTable.vue";
import CopyButton from "../components/Optimize/CopyButton.vue";
import PlanExplanation from "../components/Optimize/PlanExplanation.vue";
import { formatCompactJson } from "../components/Optimize/compactJson";
import { loadpointTitle, type Titled } from "../components/Optimize/chart";
import api from "../api";
import store from "../store";
import formatter from "../mixins/formatter";
import { resolveColors, deviceColorMap, batteryColor } from "../colors";
import {
	CURRENCY,
	OPTIMIZER_AUTOMATIC,
	type BatteryDetail,
	type DemandDetail,
	type EvOpt,
	type EvOptExplanation,
	type SelectOption,
} from "../types/evcc";

export default defineComponent({
	name: "Optimize",
	components: {
		TopHeader: Header,
		Card,
		SelectGroup,
		OptimizeHeader,
		BatteryConfigurationTable,
		SocChart,
		ChargeChart,
		PriceChart,
		TimeSeriesDataTable,
		CopyButton,
		PlanExplanation,
		AutomaticModeStrip,
		OptimizerModal,
	},
	mixins: [formatter],
	data() {
		return {
			pending: false,
			explaining: false,
			explainError: "",
			hoverX: null as number | null,
			backend: undefined as EvOpt["backend"],
		};
	},
	head() {
		return { title: "Optimize Debug" };
	},
	computed: {
		// the last explanation evcc published, in the language it was requested in
		explained(): EvOptExplanation | undefined {
			return store.state["evopt-explanation"];
		},
		appliedEvopt(): EvOpt | undefined {
			return store.state.evopt;
		},
		compareEvopt(): EvOpt | undefined {
			return store.state["evopt-compare"];
		},
		// the plan shown on the page
		evopt(): EvOpt | undefined {
			const compare = this.appliedEvopt && this.compareEvopt;
			return compare && compare.backend === this.backend ? compare : this.appliedEvopt;
		},
		backendOptions(): SelectOption<string>[] {
			return ["evcc", "eos"].map((value) => ({
				value,
				name: this.$t(`config.optimizer.backend.${value}`),
			}));
		},
		optimizer(): boolean {
			return !!store.state.optimizer;
		},
		optimizerSelfHosted(): boolean {
			return !!store.state.optimizerSelfHosted;
		},
		// a result from before the optimizer got disabled stays in the store
		hasResult(): boolean {
			return this.optimizer && !!this.evopt;
		},
		currency() {
			return store.state.currency || CURRENCY.EUR;
		},
		chargingStrategies(): string[] {
			return store.state.optimizerChargingStrategies || [];
		},
		optimizerChargingStrategy(): string {
			return store.state.optimizerChargingStrategy || "";
		},
		optimizerAutomatic(): OPTIMIZER_AUTOMATIC {
			return store.state.optimizerAutomatic || OPTIMIZER_AUTOMATIC.OFF;
		},
		isSponsor(): boolean {
			return !!store.state.sponsor?.status?.name;
		},
		netCost(): number {
			return (this.evopt?.res?.objective_value || 0) * -1;
		},
		horizonHours(): number {
			const dt = this.evopt?.req?.time_series?.dt;
			if (!dt?.length) return 0;
			return Math.round(dt.reduce((sum, s) => sum + s, 0) / 3600);
		},
		batteryEfficiencySubtitle(): string {
			const etaC = this.fmtPercentage((this.evopt?.req.eta_c || 1) * 100, 1);
			const etaD = this.fmtPercentage((this.evopt?.req.eta_d || 1) * 100, 1);
			return `${etaC} default charge efficiency ・ ${etaD} default discharge efficiency`;
		},
		deviceColors() {
			return deviceColorMap(store.state.deviceColors);
		},
		batteryDetails(): BatteryDetail[] {
			return this.evopt?.details?.batteryDetails || [];
		},
		demandDetails(): DemandDetail[] {
			return this.evopt?.details?.demandDetails || [];
		},
		// vehicle batteries and titled demand profiles are loadpoints
		loadpointColorKeys(): string[] {
			const details: Titled[] = [
				...this.batteryDetails.filter((d) => d.type === "vehicle"),
				...this.demandDetails.filter((d) => d.title),
			];
			return [...new Set(details.map(loadpointTitle))];
		},
		// loadpoints share the picker palette with History
		loadpointPalette() {
			return resolveColors(this.loadpointColorKeys, this.deviceColors);
		},
		// per-entry colors aligned with res.batteries: dedicated battery palette
		// for home batteries (same as battery page and history), picker palette
		// for loadpoints
		batteryColors(): string[] {
			let batteryIndex = 0;
			return this.batteryDetails.map((d) => {
				if (d.type === "battery") return batteryColor(batteryIndex++);
				return this.loadpointColor(d);
			});
		},
		// per-entry colors aligned with demandDetails, untitled rows stay muted
		demandColors(): string[] {
			return this.demandDetails.map(this.loadpointColor);
		},
		// loadpoints first, then batteries, matching the charging plan order
		socEntries(): SocChartEntry[] {
			const entries = this.batteryDetails.map((d, i) => ({
				index: i,
				type: d.type,
				title: d.title || d.name,
				capacity: d.capacity,
				planGoals: d.planGoals,
				color: this.batteryColors[i] || "",
			}));
			return [
				...entries.filter((e) => e.type === "vehicle"),
				...entries.filter((e) => e.type === "battery"),
			];
		},
		timeSeriesSubtitle(): string {
			return `${this.evopt?.req.time_series.dt.length || 0} steps ・ ${this.horizonHours} h horizon`;
		},
		formattedRequest() {
			return this.evopt?.req ? formatCompactJson(this.evopt.req) : "";
		},
		formattedResponse() {
			return this.evopt?.res ? formatCompactJson(this.evopt.res) : "";
		},
	},
	watch: {
		"appliedEvopt.updated"() {
			// re-enable the refresh action once a fresh optimizer run lands
			this.pending = false;
		},
	},
	methods: {
		loadpointColor(detail: Titled): string {
			return this.loadpointPalette[loadpointTitle(detail)] || "";
		},
		setHoverX(x: number | null) {
			this.hoverX = x;
		},
		setBackend(backend: EvOpt["backend"]) {
			this.backend = backend;
		},
		optimizeNow() {
			this.pending = true;
			api.post("optimize");
		},
		changeChargingStrategy(value: string) {
			api.post(`optimizerchargingstrategy/${value}`);
		},
		async explainPlan() {
			this.explaining = true;
			this.explainError = "";
			try {
				// the explanation arrives as evopt-explanation in the state
				await api.post("optimizer/explain", null, {
					params: { lang: this.$i18n.locale },
				});
			} catch (e: any) {
				// relay errors come back as 502, which the api client leaves to the caller
				this.explainError = e.response?.data?.error || e.message;
			}
			this.explaining = false;
		},
		async openOptimizerModal() {
			const modal = Modal.getOrCreateInstance(
				document.getElementById("optimizerModal") as HTMLElement
			);
			// the page has no auth guard, the modal's settings need a login
			await updateAuthStatus();
			if (!isLoggedIn() && !statusUnknown()) {
				openLoginModal(null, modal);
			} else {
				modal.show();
			}
		},
	},
});
</script>

<style scoped>
@import "../../css/breakpoints.css";
.section-title {
	margin-top: 4rem;
}
/* full-bleed over the card padding */
.divider {
	margin-left: -1.5rem;
	margin-right: -1.5rem;
}
/* card keeps its smaller padding with side insets (see Card.vue) */
@media (--below-sm) {
	:root.safe-area-side .divider {
		margin-left: -1rem;
		margin-right: -1rem;
	}
}
</style>
