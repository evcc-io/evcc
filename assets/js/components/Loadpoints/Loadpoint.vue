<template>
	<div class="loadpoint d-flex flex-column pt-4 pb-2 px-3 px-sm-4 mx-2 mx-sm-0">
		<div
			class="d-block d-sm-flex justify-content-between align-items-center mb-3"
			:class="expandLoadpointHeader ? 'd-lg-block d-xl-flex' : ''"
		>
			<div class="d-flex justify-content-between align-items-center mb-3 text-truncate">
				<h3 class="me-2 mb-0 text-truncate d-flex">
					<VehicleIcon
						v-if="chargerIcon"
						:name="chargerIcon"
						class="me-2 flex-shrink-0"
					/>
					<div class="text-truncate">
						{{ loadpointTitle }}
					</div>
				</h3>
				<LoadpointSettingsButton
					:class="expandLoadpointHeader ? 'd-lg-block d-xl-none' : ''"
					class="d-block d-sm-none"
					@click="openSettingsModal"
				/>
			</div>
			<div class="mb-3 d-flex align-items-center">
				<Mode
					class="flex-grow-1"
					v-bind="modeProps"
					@updated="setTargetMode"
					@always-charge-updated="setAlwaysCharge"
				/>
				<LoadpointSettingsButton
					:id="id"
					:class="expandLoadpointHeader ? 'd-lg-none d-xl-block' : ''"
					class="d-none d-sm-block ms-2"
					@click="openSettingsModal"
				/>
			</div>
		</div>

		<div
			v-if="remoteDisabled"
			class="alert alert-warning my-4 py-2"
			:class="`${remoteDisabled === 'hard' ? 'alert-danger' : 'alert-warning'}`"
			role="alert"
		>
			{{
				$t(
					remoteDisabled === "hard"
						? "main.loadpoint.remoteDisabledHard"
						: "main.loadpoint.remoteDisabledSoft",
					{ source: remoteDisabledSource }
				)
			}}
		</div>

		<div class="details d-flex align-items-start mb-2">
			<div>
				<div class="d-flex align-items-center">
					<LabelAndValue
						:label="$t('main.loadpoint.power')"
						:value="chargePower"
						:valueFmt="fmtPower"
						class="mb-2 text-nowrap text-truncate-xs-only"
						align="start"
					/>
					<shopicon-regular-lightning
						class="text-evcc opacity-transiton"
						:class="`opacity-${showChargingIndicator ? '100' : '0'}`"
						size="m"
					></shopicon-regular-lightning>
				</div>
				<Phases
					v-bind="phasesProps"
					class="opacity-transiton"
					:class="`opacity-${showChargingIndicator ? '100' : '0'}`"
				/>
			</div>
			<LabelAndValue
				v-if="integratedDevice"
				:label="$t('main.loadpoint.todayEnergy')"
				:value="todayEnergy"
				:valueFmt="fmtEnergy"
				align="center"
			/>
			<LabelAndValue
				v-else
				v-show="socBasedCharging"
				:label="$t('main.loadpoint.charged')"
				:value="chargedEnergy"
				:valueFmt="fmtEnergy"
				align="center"
			/>
			<LoadpointSessionInfo v-bind="sessionInfoProps" />
		</div>
		<hr class="divider" />
		<Vehicle
			class="flex-grow-1 d-flex flex-column justify-content-end"
			v-bind="vehicleProps"
			:soc-per-kwh="socPerKwh"
			@limit-soc-updated="setLimitSoc"
			@limit-energy-updated="setLimitEnergy"
			@change-vehicle="changeVehicle"
			@remove-vehicle="removeVehicle"
			@open-loadpoint-settings="openSettingsModal"
			@batteryboost-updated="setBatteryBoost"
			@open-modal="$emit('open-charging-plan-modal')"
		/>
	</div>
</template>

<script lang="ts">
import "@h2d2/shopicons/es/regular/lightning";
import "@h2d2/shopicons/es/regular/adjust";
import api from "@/api";
import sequential from "@/utils/sequential";
import Mode from "./Mode.vue";
import VehicleComponent from "../Vehicles/Vehicle.vue";
import Phases from "./Phases.vue";
import LabelAndValue from "../Helper/LabelAndValue.vue";
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import collector from "@/mixins/collector.js";
import SettingsButton from "./SettingsButton.vue";
import SettingsModal from "./SettingsModal.vue";
import VehicleIcon from "../VehicleIcon";
import SessionInfo from "./SessionInfo.vue";
import { defineComponent, type PropType } from "vue";
import type {
	CHARGE_MODE,
	ALWAYS_CHARGE,
	PHASE_ACTION,
	PV_ACTION,
	CHARGER_STATUS_REASON,
	Timeout,
	Vehicle,
	UiForecast,
	PeriodStats,
	SMART_COST_TYPE,
	BATTERY_MODE,
	LoadpointUi,
	PlanStrategy,
	LoadpointSuggestion,
} from "@/types/evcc";

const enqueueLimitSoc = sequential();

export default defineComponent({
	name: "Loadpoint",
	components: {
		Mode,
		Vehicle: VehicleComponent,
		Phases,
		LabelAndValue,
		LoadpointSettingsButton: SettingsButton,
		LoadpointSessionInfo: SessionInfo,
		VehicleIcon,
	},
	mixins: [formatter, collector],
	props: {
		id: { type: String, required: true },
		single: Boolean,

		// main
		title: String,
		mode: String as PropType<CHARGE_MODE>,
		alwaysCharge: String as PropType<ALWAYS_CHARGE>,
		effectiveMinCurrent: Number,
		effectiveMaxCurrent: Number,
		effectiveLimitSoc: Number,
		effectiveMinSoc: Number,
		limitEnergy: Number,
		remoteDisabled: String,
		remoteDisabledSource: String,
		chargeDuration: { type: Number, default: 0 },
		charging: Boolean,
		batteryBoost: Boolean,
		batteryBoostLimit: { type: Number, default: 100 },
		batteryConfigured: Boolean,
		batterySoc: Number,
		batteryMode: String as PropType<BATTERY_MODE>,

		// session
		sessionEnergy: Number,
		sessionCo2PerKWh: Number as PropType<number | null>,
		sessionPricePerKWh: Number as PropType<number | null>,
		sessionPrice: Number as PropType<number | null>,
		sessionSolarPercentage: Number,

		// charger
		chargerStatusReason: String as PropType<CHARGER_STATUS_REASON | null>,
		chargerFeatureIntegratedDevice: Boolean,
		chargerFeatureHeating: Boolean,
		chargerFeatureContinuous: Boolean,
		chargerFeatureSwitchDevice: Boolean,
		chargerIcon: String as PropType<string | null>,

		// heating display range (ui-only)
		ui: Object as PropType<LoadpointUi>,

		// vehicle
		connected: Boolean,
		// charging: Boolean,
		enabled: Boolean,
		vehicleDetectionActive: Boolean,
		vehicleRange: Number,
		vehicleSoc: { type: Number, default: 0 },
		minSocNotReached: Boolean,
		vehicleName: String,
		vehicleIcon: String,
		vehicleLimitSoc: Number,
		vehicles: Array as PropType<Vehicle[]>,
		planActive: Boolean,
		planProjectedStart: String as PropType<string | null>,
		planProjectedEnd: String as PropType<string | null>,
		planOverrun: { type: Number, default: 0 },
		planEnergy: Number,
		planTime: String as PropType<string | null>,
		effectivePlanTime: String as PropType<string | null>,
		effectivePlanSoc: Number,
		effectivePlanStrategy: Object as PropType<PlanStrategy>,
		vehicleProviderLoggedIn: Boolean,
		vehicleProviderLoginPath: String,
		vehicleProviderLogoutPath: String,

		// details
		vehicleClimaterActive: Boolean as PropType<boolean | null>,
		vehicleWelcomeActive: Boolean,
		chargePower: { type: Number, default: 0 },
		chargedEnergy: { type: Number, default: 0 },
		todayEnergy: { type: Number, default: 0 },
		last24h: Object as PropType<PeriodStats>,
		last7d: Object as PropType<PeriodStats>,
		chargeRemainingDuration: { type: Number, default: 0 },

		// other information
		phasesConfigured: Number,
		phasesActive: Number,
		chargerPhases1p3p: Boolean,
		chargerSinglePhase: Boolean,
		minCurrent: Number,
		maxCurrent: Number,
		offeredCurrent: Number,
		connectedDuration: Number,
		chargeCurrents: Array,
		chargeRemainingEnergy: Number,
		phaseAction: String as PropType<PHASE_ACTION>,
		phaseRemaining: { type: Number, default: 0 },
		pvRemaining: { type: Number, default: 0 },
		pvAction: String as PropType<PV_ACTION>,
		smartCostLimit: { type: Number as PropType<number | null>, default: null },
		smartCostType: String as PropType<SMART_COST_TYPE>,
		smartCostAvailable: Boolean,
		smartCostActive: Boolean,
		smartCostNextStart: String as PropType<string | null>,
		smartFeedInPriorityLimit: { type: Number as PropType<number | null>, default: null },
		smartFeedInPriorityAvailable: Boolean,
		smartFeedInPriorityActive: Boolean,
		smartFeedInPriorityNextStart: String as PropType<string | null>,
		optimizerControlled: Boolean,
		suggestion: Object as PropType<LoadpointSuggestion | null>,
		tariffGrid: Number,
		tariffFeedIn: Number,
		tariffCo2: Number,
		currency: String,
		multipleLoadpoints: Boolean,
		fullWidth: Boolean,
		gridConfigured: Boolean,
		pvConfigured: Boolean,
		forecast: Object as PropType<UiForecast>,
		lastSmartCostLimit: Number,
		lastSmartFeedInPriorityLimit: Number,
		vehicleKnown: Boolean,
		vehicleHasSoc: Boolean,
		vehicleNotReachable: Boolean,
		socBasedCharging: Boolean,
		socBasedPlanning: Boolean,
		capacity: Number,
		range: Number,
		rangePerSoc: Number,
		socPerKwh: { type: Number, required: true },
	},
	emits: ["open-charging-plan-modal", "open-settings-modal"],
	data() {
		return {
			tickerHandler: null as Timeout,
			phaseRemainingInterpolated: this.phaseRemaining,
			pvRemainingInterpolated: this.pvRemaining,
			chargeDurationInterpolated: this.chargeDuration,
			chargeRemainingDurationInterpolated: this.chargeRemainingDuration,
			// limit set by the user, shown until the server state follows
			pendingLimitSoc: undefined as number | undefined,
			limitSocSaves: 0,
			// values of the running saves
			sentLimitSocs: [] as number[],
		};
	},
	computed: {
		expandLoadpointHeader() {
			return this.multipleLoadpoints && !this.fullWidth;
		},
		vehicle() {
			return this.vehicles?.find((v) => v.name === this.vehicleName);
		},
		vehicleTitle() {
			return this.vehicle?.title;
		},
		loadpointTitle() {
			return this.title || this.$t("main.loadpoint.fallbackName");
		},
		integratedDevice() {
			return this.chargerFeatureIntegratedDevice;
		},
		heating() {
			return this.chargerFeatureHeating;
		},
		continuous() {
			return this.chargerFeatureContinuous;
		},
		switchDevice() {
			return this.chargerFeatureSwitchDevice;
		},
		phasesProps() {
			return {
				...this.collectProps(Phases),
				maxCurrent: this.effectiveMaxCurrent,
				phasesConfigured: Math.min(this.phasesConfigured || 3, this.vehicle?.phases || 3),
			};
		},
		modeProps() {
			return this.collectProps(Mode);
		},
		sessionInfoProps() {
			return this.collectProps(SessionInfo);
		},
		settingsModal() {
			return this.collectProps(SettingsModal);
		},
		vehicleProps() {
			return {
				...this.collectProps(VehicleComponent),
				effectiveLimitSoc: this.pendingLimitSoc ?? this.effectiveLimitSoc,
			};
		},
		showChargingIndicator() {
			return this.charging && this.chargePower > 0;
		},
		planTimeUnreachable() {
			// 1 minute tolerance
			return this.planOverrun > 60;
		},
		pvPossible() {
			return this.pvConfigured || this.gridConfigured;
		},
		batteryBoostAvailable() {
			return this.batteryConfigured;
		},
		batteryBoostActive() {
			return (
				this.batteryBoost &&
				this.charging &&
				this.mode &&
				!["off", "now"].includes(this.mode) &&
				(this.batterySoc ?? 0) >= this.batteryBoostLimit
			);
		},
		plannerForecast() {
			return this.forecast?.planner;
		},
	},
	watch: {
		effectiveLimitSoc(soc: number) {
			// may still be the result of an earlier change, other values come from other clients
			if (!this.limitSocSaves || !this.sentLimitSocs.includes(soc)) {
				this.pendingLimitSoc = undefined;
			}
		},
		phaseRemaining() {
			this.phaseRemainingInterpolated = this.phaseRemaining;
		},
		pvRemaining() {
			this.pvRemainingInterpolated = this.pvRemaining;
		},
		chargeDuration() {
			this.chargeDurationInterpolated = this.chargeDuration;
		},
		chargeRemainingDuration() {
			this.chargeRemainingDurationInterpolated = this.chargeRemainingDuration;
		},
	},
	mounted() {
		this.tickerHandler = setInterval(this.tick, 1000);
	},
	unmounted() {
		if (this.tickerHandler) {
			clearInterval(this.tickerHandler);
		}
	},
	methods: {
		tick() {
			if (this.phaseRemainingInterpolated > 0) {
				this.phaseRemainingInterpolated--;
			}
			if (this.pvRemainingInterpolated > 0) {
				this.pvRemainingInterpolated--;
			}
			if (this.chargeDurationInterpolated > 0 && this.charging) {
				this.chargeDurationInterpolated++;
			}
			if (this.chargeRemainingDurationInterpolated > 0 && this.charging) {
				this.chargeRemainingDurationInterpolated--;
			}
		},
		apiPath(func: string) {
			return "loadpoints/" + this.id + "/" + func;
		},
		setTargetMode(mode: CHARGE_MODE) {
			api.post(this.apiPath("mode") + "/" + mode);
		},
		setAlwaysCharge(value: ALWAYS_CHARGE) {
			api.post(this.apiPath("alwayscharge") + "/" + value);
		},
		async setLimitSoc(soc: number) {
			const url = this.apiPath("limitsoc") + "/" + soc;
			this.pendingLimitSoc = soc;
			if (!this.limitSocSaves) this.sentLimitSocs = [];
			this.sentLimitSocs.push(soc);
			this.limitSocSaves++;
			try {
				await enqueueLimitSoc(() => api.post(url));
				this.limitSocSaves--;
			} catch (e) {
				console.error(e);
				this.limitSocSaves--;
				if (!this.limitSocSaves) this.pendingLimitSoc = undefined;
			}
		},
		setLimitEnergy(kWh: number) {
			api.post(this.apiPath("limitenergy") + "/" + kWh);
		},
		changeVehicle(name: string) {
			api.post(this.apiPath("vehicle") + `/${name}`);
		},
		removeVehicle() {
			api.delete(this.apiPath("vehicle"));
		},
		setBatteryBoost(batteryBoost: boolean) {
			api.post(this.apiPath("batteryboost") + `/${batteryBoost ? "1" : "0"}`);
		},
		fmtPower(value: number) {
			return this.fmtW(value, POWER_UNIT.AUTO);
		},
		fmtEnergy(value: number) {
			return this.fmtWh(value, POWER_UNIT.AUTO);
		},
		openSettingsModal() {
			this.$emit("open-settings-modal");
		},
	},
});
</script>

<style scoped>
@import "../../../css/breakpoints.css";

.loadpoint {
	border-radius: 2rem;
	color: var(--evcc-default-text);
	background: var(--evcc-box);
	border: 1px solid var(--bs-border-color-translucent);
}

.details > div {
	flex-grow: 1;
	flex-shrink: 1;
	flex-basis: 0;
	min-width: 0;
}
.details > div:nth-child(2) {
	text-align: center;
}
.details > div:nth-child(3) {
	text-align: right;
}
.opacity-transiton {
	transition: opacity var(--evcc-transition-slow) ease-in;
}
.divider {
	border: none;
	border-bottom-width: 1px;
	border-bottom-style: solid;
	border-bottom-color: var(--evcc-gray);
	background: none;
	opacity: 0.5;
	margin: 0 -1rem;
}
/* breakpoint sm */
@media (--sm-and-up) {
	.divider {
		margin: 0 -1.5rem;
	}
}
</style>
