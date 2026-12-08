<template>
	<GenericModal
		id="loadpointModal"
		ref="modal"
		config-modal-name="loadpoint"
		:prevent-dismiss="dirty"
		:title="modalTitle"
		data-testid="loadpoint-modal"
		@open="onOpen"
		@close="onClose"
		@dismiss="onDismiss"
	>
		<CreateFlowStatus
			v-if="autoCreate"
			:in-progress="autoCreateInProgress"
			:creating-text="$t(`config.loadpoint.creating.${loadpointType}`)"
			:success-text="$t('config.loadpoint.created', { name: values.title })"
		>
			<template #actions>
				<a href="#" @click.prevent="autoCreate = false">
					{{ $t("config.loadpoint.advancedConfig") }}
				</a>
				<button type="button" class="btn btn-primary" @click="finish">
					{{ $t("config.general.continue") }}
				</button>
			</template>
		</CreateFlowStatus>
		<div v-else-if="!loadpointType" class="d-flex flex-column gap-4">
			<NewDeviceButton
				v-for="t in typeChoices"
				:key="t"
				:title="$t(`config.loadpoint.option.${t}`)"
				class="addButton"
				@click="selectType(t)"
			/>
		</div>
		<form
			v-else
			ref="form"
			class="container mx-0 px-0"
			@submit.prevent="isNew ? create() : update()"
		>
			<FormRow
				id="loadpointParamTitle"
				:label="$t('config.loadpoint.titleLabel')"
				:example="
					loadpointType ? $t(`config.loadpoint.titleExample.${loadpointType}`) : undefined
				"
			>
				<PropertyField
					id="loadpointParamTitle"
					v-model="values.title"
					type="String"
					required
				/>
			</FormRow>
			<FormRow
				v-if="charger || !isNew"
				id="loadpointParamCharger"
				:label="$t(`config.loadpoint.chargerLabel.${loadpointType}`)"
				:error="!charger ? $t(`config.loadpoint.chargerError.${loadpointType}`) : undefined"
			>
				<DeviceRefBox
					compact
					:title="chargerTitle"
					:error="!charger || hasDeviceError('charger', values.charger)"
					@edit="editCharger"
				/>
			</FormRow>
			<div v-else class="d-flex justify-content-end">
				<button
					class="btn btn-outline-primary"
					type="submit"
					:disabled="values.title?.length === 0"
					@click.prevent="editCharger"
				>
					{{ addChargerLabel }}
				</button>
			</div>
			<FormRow
				v-if="charger || !isNew"
				id="loadpointParamMeter"
				:class="{ 'mb-6': !chargerIsHeating }"
				:label="$t('config.loadpoint.energyMeterLabel')"
				:help="values.meter ? $t('config.loadpoint.energyMeterHelp') : undefined"
				optional
			>
				<DeviceRefBox
					v-if="values.meter"
					compact
					:title="meterTitle"
					:error="hasDeviceError('meter', values.meter)"
					@edit="editMeter"
				/>
				<button
					v-else
					type="button"
					class="d-flex btn btn-sm btn-outline-secondary border-0 align-items-center gap-2 evcc-gray"
					tabindex="0"
					@click="editMeter"
				>
					<shopicon-regular-plus size="s" class="flex-shrink-0"></shopicon-regular-plus>
					{{ $t("config.loadpoint.addMeter") }}
				</button>
			</FormRow>
			<FormRow
				v-if="chargerIsHeating"
				id="loadpointParamTempSensor"
				class="mb-6"
				:label="$t('config.loadpoint.tempSensorLabel')"
				:help="values.tempSensor ? $t('config.loadpoint.tempSensorHelp') : undefined"
				optional
			>
				<DeviceRefBox
					v-if="values.tempSensor"
					compact
					:title="tempSensorTitle"
					:error="hasDeviceError('tempsensor', values.tempSensor)"
					@edit="editTempSensor"
				/>
				<button
					v-else
					type="button"
					class="d-flex btn btn-sm btn-outline-secondary border-0 align-items-center gap-2 evcc-gray"
					tabindex="0"
					@click="editTempSensor"
				>
					<shopicon-regular-plus size="s" class="flex-shrink-0"></shopicon-regular-plus>
					{{ $t("config.loadpoint.addTempSensor") }}
				</button>
			</FormRow>

			<div v-if="values.charger || !isNew">
				<div class="collapsible-wrapper" :class="{ open: !isNew }">
					<div class="collapsible-content ring-space">
						<FormRow
							id="loadpointMode"
							class="mt-4"
							:label="$t('config.loadpoint.defaultModeLabel')"
							:help="
								values.defaultMode === ''
									? $t(`config.loadpoint.defaultModeHelpKeep`)
									: $t(`config.loadpoint.defaultModeHelp.${loadpointType}`)
							"
						>
							<PropertyField
								id="loadpointMode"
								v-model="values.defaultMode"
								type="Choice"
								class="w-100"
								:choice="defaultModeOptions"
							/>
						</FormRow>

						<h6>{{ $t("config.loadpoint.solarTitle") }}</h6>

						<FormRow
							v-if="showPriority"
							id="loadpointParamPriority"
							:label="$t('config.loadpoint.priorityLabel')"
							:help="$t('config.loadpoint.priorityHelp')"
						>
							<PropertyField
								id="loadpointParamPriority"
								v-model="values.priority"
								type="Choice"
								size="w-100"
								class="me-2"
								required
								:choice="priorityOptions"
							/>
						</FormRow>

						<div class="mb-4">
							<div class="d-flex flex-wrap flex-sm-nowrap gap-4">
								<FormRow
									id="loadpointEnableDelay"
									:label="$t('config.loadpoint.thresholdEnableDelayLabel')"
									class="mb-0"
								>
									<PropertyField
										id="loadpointEnableDelay"
										v-model="values.thresholds.enable.delay"
										type="Duration"
										legacy-duration
										unit="minute"
										size="w-25 w-min-200"
										required
									/>
								</FormRow>
								<FormRow
									id="loadpointDisableDelay"
									:label="$t('config.loadpoint.thresholdDisableDelayLabel')"
									class="mb-0"
								>
									<PropertyField
										id="loadpointDisableDelay"
										v-model="values.thresholds.disable.delay"
										type="Duration"
										legacy-duration
										unit="minute"
										size="w-25 w-min-200"
										required
									/>
								</FormRow>
							</div>
							<div class="form-text evcc-gray">
								<div v-if="enableDelayHelp">{{ enableDelayHelp }}</div>
								<div v-if="disableDelayHelp">{{ disableDelayHelp }}</div>
							</div>
						</div>

						<PropertyCollapsible :expanded="thresholdsExpanded" class="mb-4">
							<template #advanced>
								<div class="d-flex flex-wrap flex-sm-nowrap gap-4">
									<FormRow
										id="loadpointEnableThreshold"
										:label="$t('config.loadpoint.thresholdEnableLabel')"
										class="mb-0"
									>
										<PropertyField
											id="loadpointEnableThreshold"
											v-model="values.thresholds.enable.threshold"
											type="Float"
											unit="W"
											size="w-25 w-min-200"
											required
										/>
									</FormRow>
									<FormRow
										id="loadpointDisableThreshold"
										:label="$t('config.loadpoint.thresholdDisableLabel')"
										class="mb-0"
									>
										<PropertyField
											id="loadpointDisableThreshold"
											v-model="values.thresholds.disable.threshold"
											type="Float"
											unit="W"
											size="w-25 w-min-200"
											required
										/>
									</FormRow>
								</div>
								<div class="form-text evcc-gray">
									<div v-if="enableThresholdHelp">{{ enableThresholdHelp }}</div>
									<div v-if="disableThresholdHelp">
										{{ disableThresholdHelp }}
									</div>
									<div class="mt-2">
										{{ thresholdsNote }}
										<a :href="thresholdsDocsLink" target="_blank">
											{{ $t("config.general.docsLink") }}
										</a>
									</div>
									<div v-if="thresholdsSet" class="mt-2">
										{{ thresholdsSliderDisabled }}
										<a href="#" @click.prevent="resetThresholds">
											{{ $t("config.loadpoint.solarShareReset") }}
										</a>
									</div>
								</div>
							</template>
						</PropertyCollapsible>

						<FormRow
							v-if="chargerIsSwitchDevice"
							id="loadpointExpectedPower"
							:label="$t('config.loadpoint.expectedPowerLabel')"
							:help="expectedPowerHelp"
						>
							<div class="d-flex align-items-center gap-2">
								<PropertyField
									id="loadpointExpectedPower"
									v-model="expectedPower"
									type="Int"
									unit="W"
									size="w-25 w-min-200"
									required
									@input="updateExpectedPower"
								/>
								<span class="evcc-gray text-nowrap power-hint">
									≈ {{ expectedCurrentHint }}
								</span>
							</div>
						</FormRow>

						<template v-else>
							<h6>
								{{ $t("config.loadpoint.electricalTitle") }}
								<small class="text-muted">{{
									$t("config.loadpoint.electricalSubtitle")
								}}</small>
							</h6>

							<template v-if="!chargerIsSinglePhase">
								<FormRow
									v-if="chargerSupports1p3p"
									id="loadpointParamPhases"
									:label="$t('config.loadpoint.phasesAutomatic')"
									:help="$t('config.loadpoint.phasesAutomaticHelp')"
								>
								</FormRow>
								<FormRow
									v-else
									id="loadpointParamPhases"
									:label="$t('config.loadpoint.phasesLabel')"
									:help="$t('config.loadpoint.phasesHelp')"
								>
									<SelectGroup
										id="loadpointParamPhases"
										v-model="values.phasesConfigured"
										class="w-100"
										:options="phasesOptions"
										transparent
										equal-width
									/>
								</FormRow>
							</template>

							<div class="row mb-4">
								<FormRow
									id="loadpointMinCurrent"
									:label="$t('config.loadpoint.minCurrentLabel')"
									class="col-sm-6 mb-sm-0"
									:warning="minCurrentWarning"
								>
									<div class="d-flex align-items-center gap-2">
										<PropertyField
											id="loadpointMinCurrent"
											v-model="values.minCurrent"
											type="Float"
											unit="A"
											size="w-50 w-sm-100"
											required
										/>
										<span class="evcc-gray text-nowrap power-hint">
											≈ {{ minPowerHint }}
										</span>
									</div>
								</FormRow>

								<FormRow
									id="loadpointMaxCurrent"
									:label="$t('config.loadpoint.maxCurrentLabel')"
									class="col-sm-6 mb-0"
									:warning="maxCurrentWarning"
								>
									<div class="d-flex align-items-center gap-2">
										<PropertyField
											id="loadpointMaxCurrent"
											v-model="values.maxCurrent"
											type="Float"
											unit="A"
											size="w-50 w-sm-100"
											required
										/>
										<span class="evcc-gray text-nowrap power-hint">
											≈ {{ maxPowerHint }}
										</span>
									</div>
								</FormRow>
								<div class="col-12 form-text evcc-gray hyphenate">
									{{ $t(`config.loadpoint.currentRangeHelp.${loadpointType}`) }}
								</div>
							</div>
						</template>

						<div v-if="showCircuit">
							<FormRow
								id="loadpointParamCircuit"
								:label="$t('config.loadpoint.circuitLabel')"
								:help="$t('config.loadpoint.circuitHelp')"
							>
								<InvalidReferenceAlert
									v-if="invalidCircuit"
									:message="$t('config.loadpoint.circuitInvalid')"
									:value="values.circuit"
									@remove="values.circuit = ''"
								/>
								<PropertyField
									v-else
									id="loadpointParamCircuit"
									v-model="values.circuit"
									type="Choice"
									class="me-2"
									:choice="circuitOptions"
								/>
							</FormRow>
						</div>

						<div v-if="!chargerIsIntegratedDevice">
							<h6>{{ $t("config.loadpoint.vehiclesTitle") }}</h6>

							<InvalidReferenceAlert
								v-if="invalidVehicle"
								:message="$t('config.loadpoint.vehicleInvalid')"
								:value="values.vehicle"
								@remove="values.vehicle = ''"
							/>
							<div v-else-if="vehicleOptions.length">
								<FormRow
									id="loadpointParamVehicle"
									:label="$t('config.loadpoint.vehicleLabel')"
									:help="
										values.vehicle
											? $t('config.loadpoint.vehicleHelpDefault')
											: $t('config.loadpoint.vehicleHelpAutoDetection')
									"
								>
									<PropertyField
										id="loadpointParamVehicle"
										v-model="values.vehicle"
										type="Choice"
										class="me-2"
										:choice="allVehicleOptions"
									/>
								</FormRow>

								<FormRow
									id="loadpointPollMode"
									:label="$t('config.loadpoint.pollModeLabel')"
									:help="
										values.soc.poll.mode === 'charging'
											? $t('config.loadpoint.pollModeChargingHelp')
											: values.soc.poll.mode === 'connected'
												? $t('config.loadpoint.pollModeConnectedHelp')
												: values.soc.poll.mode === 'always'
													? $t('config.loadpoint.pollModeAlwaysHelp')
													: undefined
									"
								>
									<SelectGroup
										id="loadpointPollMode"
										v-model="values.soc.poll.mode"
										class="w-100"
										:options="[
											{
												value: 'charging',
												name: $t('config.loadpoint.pollModeCharging'),
											},
											{
												value: 'connected',
												name: $t('config.loadpoint.pollModeConnected'),
											},
											{
												value: 'always',
												name: $t('config.loadpoint.pollModeAlways'),
											},
										]"
										transparent
									/>
								</FormRow>
								<FormRow
									v-if="values.soc.poll.mode !== 'charging'"
									id="loadpointPollInterval"
									class="ms-3 mb-5"
									:label="$t('config.loadpoint.pollIntervalLabel')"
									:help="$t('config.loadpoint.pollIntervalHelp')"
									:danger="$t('config.loadpoint.pollIntervalDanger')"
								>
									<PropertyField
										id="loadpointPollInterval"
										v-model="values.soc.poll.interval"
										type="Duration"
										legacy-duration
										unit="minute"
										size="w-25 w-min-200"
										class="me-2"
										required
									/>
								</FormRow>

								<div>
									<div class="d-flex mb-4">
										<input
											id="loadpointEstimate"
											v-model="values.soc.estimate"
											class="form-check-input"
											type="checkbox"
										/>
										<label
											class="form-check-label ms-2"
											for="loadpointEstimate"
										>
											{{ $t("config.loadpoint.estimateLabel") }}
										</label>
									</div>
								</div>
							</div>
							<div v-else>
								<p class="text-muted">{{ $t("config.loadpoint.noVehicles") }}</p>
							</div>
						</div>

						<div v-if="chargerIsHeating">
							<h6 class="mb-2">{{ $t("config.loadpoint.demandPredictor.title") }}</h6>
							<p class="text-muted">
								{{ $t("config.loadpoint.demandPredictor.description") }}
							</p>
							<FormRow
								id="loadpointDemandPredictor"
								:label="$t('config.loadpoint.demandPredictor.label')"
								:help="demandPredictorHelp"
							>
								<select
									id="loadpointDemandPredictor"
									v-model="demandPredictorSelection"
									class="form-select"
								>
									<optgroup
										v-for="group in demandPredictorGroups"
										:key="group.label"
										:label="group.label"
									>
										<option
											v-for="option in group.options"
											:key="option.value"
											:value="option.value"
										>
											{{ option.label }}
										</option>
									</optgroup>
								</select>
								<template #footer>
									<div v-if="temperatureTariffMissing" class="text-warning mt-1">
										{{ $t("config.loadpoint.demandPredictor.noTempTariff") }}
										<a href="#" @click.prevent="addTemperatureTariff">
											{{
												$t(
													"config.loadpoint.demandPredictor.noTempTariffLink"
												)
											}}
										</a>
									</div>
								</template>
							</FormRow>
						</div>

						<div v-if="chargerIsHeating">
							<h6 class="mb-2">{{ $t("config.loadpoint.temperatureRangeTitle") }}</h6>
							<p class="text-muted">
								{{ $t("config.loadpoint.temperatureRangeHelp") }}
							</p>
							<div class="row">
								<FormRow
									id="loadpointMinTemp"
									:label="$t('config.loadpoint.minTempLabel')"
									class="col-sm-6 mb-sm-0"
								>
									<PropertyField
										id="loadpointMinTemp"
										v-model="values.ui.minTemp"
										type="Float"
										unit="°C"
										size="w-25 w-min-200"
										class="me-2"
									/>
								</FormRow>

								<FormRow
									id="loadpointMaxTemp"
									:label="$t('config.loadpoint.maxTempLabel')"
									class="col-sm-6 mb-sm-0"
									:help="
										values.ui.maxTemp <= values.ui.minTemp
											? $t('config.loadpoint.maxTempHelp')
											: undefined
									"
								>
									<PropertyField
										id="loadpointMaxTemp"
										v-model="values.ui.maxTemp"
										type="Float"
										unit="°C"
										size="w-25 w-min-200"
										class="me-2"
									/>
								</FormRow>
							</div>
						</div>
					</div>
				</div>
			</div>

			<div
				v-if="values.charger"
				class="mt-5 mb-4 d-flex flex-wrap justify-content-between align-items-center gap-2"
			>
				<div class="d-flex flex-wrap align-items-center gap-1">
					<button
						v-if="isDeletable"
						type="button"
						class="btn btn-link text-danger"
						@click.prevent="remove"
					>
						{{ $t("config.meter.delete") }}
					</button>
					<button
						v-else
						type="button"
						class="btn btn-link text-muted btn-cancel"
						data-bs-dismiss="modal"
					>
						{{ $t("config.loadpoint.cancel") }}
					</button>
					<button
						v-if="isDeletable"
						type="button"
						class="btn btn-link text-muted"
						@click.prevent="handleDisable(!isDisabled)"
					>
						{{
							isDisabled ? $t("config.general.enable") : $t("config.general.disable")
						}}
					</button>
				</div>
				<button type="submit" class="btn btn-primary" :disabled="saving">
					<span
						v-if="saving"
						class="spinner-border spinner-border-sm"
						role="status"
						aria-hidden="true"
					></span>
					{{ $t("config.loadpoint.save") }}
				</button>
			</div>
		</form>
	</GenericModal>
</template>

<script lang="ts">
import type { PropType } from "vue";
import FormRow from "./FormRow.vue";
import PropertyCollapsible from "./PropertyCollapsible.vue";
import PropertyField from "./PropertyField.vue";
import SelectGroup from "../Helper/SelectGroup.vue";
import api from "@/api";
import { docsPrefix } from "@/i18n";
import GenericModal from "../Helper/GenericModal.vue";
import chargeModeLabelKey from "@/utils/chargeModeLabel";
import deepClone from "@/utils/deepClone";
import { currentToPower, powerToCurrent } from "@/utils/phasePower";
import sleep from "@/utils/sleep";
import formatter, { POWER_UNIT } from "@/mixins/formatter";
import DeviceRefBox from "./DeviceRefBox.vue";
import NewDeviceButton from "./NewDeviceButton.vue";
import InvalidReferenceAlert from "./InvalidReferenceAlert.vue";
import CreateFlowStatus from "./CreateFlowStatus.vue";
import { handleError, customChargerName, createDeviceUtils } from "./DeviceModal";
import { getModal, openModal, replaceModal, closeModal } from "@/configModal";
import {
	CHARGE_MODE,
	GRID_CONNECTION,
	LOADPOINT_TYPE,
	type DeviceType,
	type LoadpointType,
	type ConfigCharger,
	type ConfigMeter,
	type ConfigTempSensor,
	type VehicleOption,
	type ConfigCircuit,
	type ConfigLoadpoint,
	type DemandPredictor,
} from "@/types/evcc";

const nsPerMin = 60 * 1e9;

const DEMAND_PREDICTORS: DemandPredictor[] = ["daily", "weekday", "temperature"];

const { OFF, SMART, NOW } = CHARGE_MODE;

const defaultValues = {
	id: undefined,
	title: "",
	phasesConfigured: 3,
	minCurrent: 6,
	maxCurrent: 16,
	priority: 0,
	defaultMode: "",
	thresholds: {
		enable: { delay: 1 * nsPerMin, threshold: 0 },
		disable: { delay: 3 * nsPerMin, threshold: 0 },
	},
	soc: {
		poll: { mode: "charging", interval: 60 * nsPerMin },
		estimate: true,
	},
	ui: {
		minTemp: 0,
		maxTemp: 100,
	},
	vehicle: "",
	charger: "",
	circuit: "",
	meter: "",
	tempSensor: "",
} as ConfigLoadpoint;

export default {
	name: "LoadpointModal",
	components: {
		FormRow,
		PropertyCollapsible,
		PropertyField,
		GenericModal,
		SelectGroup,
		DeviceRefBox,
		NewDeviceButton,
		InvalidReferenceAlert,
		CreateFlowStatus,
	},
	mixins: [formatter],
	props: {
		vehicleOptions: { type: Array as PropType<VehicleOption[]>, default: () => [] },
		loadpointCount: { type: Number, default: 0 },
		chargers: { type: Array as PropType<ConfigCharger[]>, default: () => [] },
		chargerValues: { type: Object, default: () => {} },
		meters: { type: Array as PropType<ConfigMeter[]>, default: () => [] },
		tempSensors: { type: Array as PropType<ConfigTempSensor[]>, default: () => [] },
		circuits: { type: Array as PropType<ConfigCircuit[]>, default: () => [] },
		hasDeviceError: {
			type: Function as PropType<(type: DeviceType, name: string) => boolean>,
			default: () => false,
		},
		voltage: Number,
		gridConnection: String as PropType<GRID_CONNECTION>,
		temperatureTariffConfigured: Boolean,
	},
	emits: ["changed", "dismissed", "disable"],
	data() {
		return {
			isModalVisible: false,
			saving: false,
			values: deepClone(defaultValues) as ConfigLoadpoint,
			baseline: JSON.stringify(defaultValues),
			thresholdsExpanded: false,
			autoCreate: false,
			autoCreateInProgress: false,
			tab: "solar",
		};
	},
	computed: {
		id(): number | undefined {
			return getModal("loadpoint")?.id;
		},
		defaultDemandPredictor(): DemandPredictor {
			return this.chargerStatus?.demandPredictor?.value ?? "daily";
		},
		demandPredictorGroups() {
			const t = (key: string) => this.$t(`config.loadpoint.demandPredictor.${key}`);
			const label = (profile: DemandPredictor) => t(`${profile}.label`);
			return [
				{
					label: t("defaultGroup"),
					options: [{ value: "", label: label(this.defaultDemandPredictor) }],
				},
				{
					label: t("profilesGroup"),
					options: DEMAND_PREDICTORS.map((value) => ({ value, label: label(value) })),
				},
			];
		},
		demandPredictorSelection: {
			get(): string {
				return this.values.demandPredictor ?? "";
			},
			set(value: string) {
				this.values.demandPredictor = (value as DemandPredictor) || undefined;
			},
		},
		activeDemandPredictor(): DemandPredictor {
			return this.values.demandPredictor || this.defaultDemandPredictor;
		},
		demandPredictorHelp(): string {
			return this.$t(
				`config.loadpoint.demandPredictor.${this.activeDemandPredictor}.description`
			);
		},
		temperatureTariffMissing(): boolean {
			return (
				this.activeDemandPredictor === "temperature" && !this.temperatureTariffConfigured
			);
		},
		thresholdsSet(): boolean {
			const { enable, disable } = this.values.thresholds;
			return !!(enable.threshold || disable.threshold);
		},
		thresholdsNote(): string {
			return this.$t(`config.loadpoint.thresholdsNote.${this.loadpointType}`, {
				page: this.$t("tabBar.charge"),
				slider: this.$t("main.loadpointSettings.solarShare.label"),
			});
		},
		thresholdsSliderDisabled(): string {
			return this.$t("config.loadpoint.thresholdsSliderDisabled", {
				slider: this.$t("main.loadpointSettings.solarShare.label"),
			});
		},
		thresholdsDocsLink(): string {
			return `${docsPrefix()}/reference/configuration/loadpoints/#enable`;
		},
		// cleared fields are "", skip their help text
		enableDelayHelp(): string {
			const { delay } = this.values.thresholds.enable;
			if (typeof delay !== "number") return "";
			return this.$t("config.loadpoint.thresholdEnableDelayHelp", {
				delay: this.fmtDurationNs(delay, true, "m"),
			});
		},
		disableDelayHelp(): string {
			const { delay } = this.values.thresholds.disable;
			if (typeof delay !== "number") return "";
			return this.$t("config.loadpoint.thresholdDisableDelayHelp", {
				delay: this.fmtDurationNs(delay, true, "m"),
			});
		},
		enableThresholdHelp(): string {
			const { threshold, delay } = this.values.thresholds.enable;
			if (!threshold || typeof delay !== "number") return "";
			if (threshold > 0) return this.$t("config.loadpoint.thresholdEnableHelpInvalid");
			return this.$t("config.loadpoint.thresholdEnableHelpNegative", {
				surplus: this.fmtW(-threshold, POWER_UNIT.AUTO),
				delay: this.fmtDurationNs(delay, true, "m"),
			});
		},
		disableThresholdHelp(): string {
			const { threshold, delay } = this.values.thresholds.disable;
			if (!threshold || typeof delay !== "number") return "";
			if (threshold < 0) return this.$t("config.loadpoint.thresholdDisableHelpInvalid");
			return this.$t("config.loadpoint.thresholdDisableHelpPositive", {
				power: this.fmtW(threshold, POWER_UNIT.AUTO),
				delay: this.fmtDurationNs(delay, true, "m"),
			});
		},
		dirty(): boolean {
			return JSON.stringify(this.values) !== this.baseline;
		},
		selectedType(): LoadpointType | undefined {
			return getModal("loadpoint")?.type as LoadpointType | undefined;
		},
		modalTitle() {
			if (this.autoCreate && !this.autoCreateInProgress) {
				return this.$t(`config.loadpoint.createdTitle.${this.loadpointType}`);
			}
			if (this.isNew || this.autoCreate) {
				return this.$t(`config.loadpoint.titleAdd.${this.loadpointType || "unknown"}`);
			}
			return this.$t(`config.loadpoint.titleEdit.${this.loadpointType || "unknown"}`);
		},
		isNew() {
			return this.id === undefined;
		},
		charger() {
			return this.chargers.find((c) => c.name === this.values.charger);
		},
		chargerType() {
			if (!this.charger) {
				return null;
			}
			return this.chargerIsHeating ? LOADPOINT_TYPE.HEATING : LOADPOINT_TYPE.CHARGING;
		},
		chargerTitle() {
			if (!this.charger) return "";
			const title =
				this.charger.deviceProduct ||
				this.charger.config?.template ||
				this.$t(customChargerName(this.charger.type, this.chargerIsHeating));
			return title;
		},
		chargerStatus() {
			if (!this.chargerValues || !this.values.charger) {
				return null;
			}
			return this.chargerValues[this.values.charger] || null;
		},
		chargerSupports1p3p() {
			return this.chargerStatus?.phases1p3p?.value || false;
		},
		chargerIsSinglePhase() {
			return this.chargerStatus?.singlePhase?.value || false;
		},
		chargerIsIntegratedDevice() {
			return this.chargerStatus?.integratedDevice?.value || false;
		},
		chargerIsSwitchDevice() {
			return this.chargerStatus?.switchDevice?.value || false;
		},
		chargerIsContinuous() {
			return this.chargerStatus?.continuous?.value || false;
		},
		chargerIsHeating() {
			return this.chargerStatus?.heating?.value === true;
		},
		meterTitle() {
			const name = this.values.meter;
			if (!name) return "";
			const meter = this.meters.find((m) => m.name === name);
			const title =
				meter?.deviceProduct ||
				meter?.config?.template ||
				this.$t("config.general.customOption");
			return title;
		},
		tempSensorTitle() {
			const name = this.values.tempSensor;
			if (!name) return "";
			const tempSensor = this.tempSensors.find((t) => t.name === name);
			return (
				tempSensor?.deviceProduct ||
				tempSensor?.config?.template ||
				this.$t("config.general.customOption")
			);
		},
		isDeletable() {
			return !this.isNew;
		},
		isDisabled() {
			return Boolean(this.values.disable);
		},
		showPriority() {
			return this.isNew ? this.loadpointCount > 0 : this.loadpointCount > 1;
		},
		priorityOptions() {
			const result = Array.from({ length: 11 }, (_, i) => ({ key: i, name: `${i}` })) as {
				key?: number;
				name: string;
			}[];
			result[0]!.name = "0 (default)";
			result[10]!.name = "10 (highest)";
			return result;
		},
		minCurrentWarning() {
			return this.values.minCurrent < 6 && !this.chargerIsHeating
				? this.$t("config.loadpoint.minCurrentHelp")
				: undefined;
		},
		maxCurrentWarning() {
			return this.values.maxCurrent < this.values.minCurrent
				? this.$t("config.loadpoint.maxCurrentHelp")
				: undefined;
		},
		minPhases() {
			return this.values.phasesConfigured || 1;
		},
		// switch devices: min current is the expected draw
		expectedPower: {
			get(): number {
				return Math.round(
					currentToPower(
						this.values.minCurrent,
						this.minPhases,
						this.voltage,
						this.gridConnection
					)
				);
			},
			set(power: number) {
				const current = powerToCurrent(
					power,
					this.minPhases,
					this.voltage,
					this.gridConnection
				);
				this.values.minCurrent = Math.round(current * 1000) / 1000;
			},
		},
		expectedPowerHelp() {
			return this.chargerIsContinuous
				? this.$t("config.loadpoint.expectedPowerHelpBoost")
				: this.$t("config.loadpoint.expectedPowerHelp");
		},
		expectedCurrentHint() {
			return this.fmtA(this.values.minCurrent);
		},
		maxPhases() {
			return this.values.phasesConfigured || 3;
		},
		minPowerHint() {
			return this.fmtPhasePower(
				this.values.minCurrent,
				this.minPhases,
				this.voltage,
				this.gridConnection
			);
		},
		maxPowerHint() {
			return this.fmtPhasePower(
				this.values.maxCurrent,
				this.maxPhases,
				this.voltage,
				this.gridConnection
			);
		},
		phasesOptions() {
			return [
				{ value: 1, name: this.$t("config.loadpoint.phases1p") },
				{ value: 3, name: this.$t("config.loadpoint.phases3p") },
			];
		},
		defaultModeOptions(): { key: CHARGE_MODE; name: string }[] {
			// empty option is provided by PropertyField placeholder
			return [OFF, SMART, NOW].map((key) => ({
				key,
				name: this.$t(
					chargeModeLabelKey(key, this.chargerIsContinuous, this.chargerIsSwitchDevice)
				),
			}));
		},
		showCircuit() {
			return this.circuits.length > 0 || !!this.values.circuit;
		},
		invalidCircuit() {
			const { circuit } = this.values;
			return circuit && !this.circuitOptions.some((c) => c.key === circuit);
		},
		circuitOptions() {
			// empty option is provided by PropertyField placeholder
			return this.circuits.map((c) => ({
				key: c.name,
				name: c.deviceTitle || c.config?.title || c.name,
			}));
		},
		invalidVehicle() {
			const { vehicle } = this.values;
			return vehicle && !this.vehicleOptions.some(({ key }) => key === vehicle);
		},
		allVehicleOptions() {
			return [
				{ key: "", name: this.$t("config.loadpoint.vehicleAutoDetection") },
				{ key: null, name: null },
				...this.vehicleOptions,
			];
		},
		typeChoices(): LoadpointType[] {
			return Object.values(LOADPOINT_TYPE);
		},
		loadpointType(): LoadpointType | null {
			return this.selectedType ?? this.chargerType;
		},
		addChargerLabel() {
			if (this.loadpointType) {
				return this.$t(`config.loadpoint.addCharger.${this.loadpointType}`);
			}
			return "";
		},
	},
	watch: {
		isModalVisible(visible) {
			if (visible) {
				if (this.values?.id !== this.id) {
					// loadpoint changed
					this.reset();
					if (this.id) {
						this.loadConfiguration();
					}
				}
			}
		},
		id(newId) {
			// replaceModal swaps the id in place (after create) without a remount
			if (this.isModalVisible && newId !== undefined && this.values?.id !== newId) {
				this.loadConfiguration();
			}
		},
		chargerSupports1p3p() {
			this.updatePhases();
		},
		chargerIsSinglePhase() {
			this.updatePhases();
		},
	},
	methods: {
		resetThresholds() {
			this.values.thresholds.enable.threshold = 0;
			this.values.thresholds.disable.threshold = 0;
		},
		reset() {
			this.values = deepClone(defaultValues);
			this.autoCreate = false;
			this.autoCreateInProgress = false;
			this.thresholdsExpanded = false;
			this.updatePhases();
			this.rebaseline();
		},
		rebaseline() {
			this.baseline = JSON.stringify(this.values);
		},
		async loadConfiguration() {
			try {
				const res = await api.get(`config/loadpoints/${this.id}`);
				this.values = deepClone(res.data);
				this.thresholdsExpanded = this.thresholdsSet;
				this.updatePhases();
				this.rebaseline();
			} catch (e) {
				console.error(e);
			}
		},
		async emitChanged(action: "added" | "updated" | "removed") {
			const result = { action };
			await closeModal(result);
			this.$emit("changed", result);
		},
		async update() {
			this.saving = true;
			try {
				const values = deepClone(this.values);
				await api.put(`config/loadpoints/${this.id}`, values);
				this.emitChanged("updated");
			} catch (e) {
				handleError(e, "update failed");
			}
			this.saving = false;
		},
		async remove() {
			try {
				await api.delete(`config/loadpoints/${this.id}`);
				this.emitChanged("removed");
			} catch (e) {
				console.error(e);
				alert("delete failed");
			}
		},
		async handleDisable(disable: boolean) {
			if (this.id === undefined) return;
			this.$emit("disable", { id: this.id, disable });
			await closeModal();
		},
		async create() {
			this.autoCreate = true;
			this.autoCreateInProgress = true;
			await sleep(1000); // ux pause
			try {
				for (let i = 0; !this.chargerStatus && i < 100; i++) {
					await sleep(50);
				}
				const res = await api.post("config/loadpoints", this.values);
				this.$emit("changed", { action: "added" });
				// edit mode of the newly loadpoint
				replaceModal("loadpoint", {
					id: res.data?.id,
					type: this.loadpointType || undefined,
				});
				this.autoCreateInProgress = false;
			} catch (e) {
				this.autoCreate = false;
				this.autoCreateInProgress = false;
				handleError(e, "create failed");
			}
		},
		async finish() {
			await closeModal({ action: "added" });
			this.reset();
		},
		onOpen() {
			this.isModalVisible = true;
		},
		onClose() {
			this.isModalVisible = false;
		},
		async onDismiss() {
			// closeModal already cleared the route id, so check values.id, not isNew
			if (!this.values.id && !this.autoCreate) {
				await this.cleanupDevice("charger", this.values.charger, this.chargers);
				await this.cleanupDevice("meter", this.values.meter, this.meters);
				await this.cleanupDevice("tempsensor", this.values.tempSensor, this.tempSensors);
				this.$emit("dismissed");
				this.reset();
				return;
			}
			// keep values so reopening the same loadpoint stays populated
			this.autoCreate = false;
			this.autoCreateInProgress = false;
		},
		async cleanupDevice(type: DeviceType, name: string, list: { name: string; id: number }[]) {
			const id = list.find((d) => d.name === name)?.id;
			if (id === undefined) return;
			try {
				await createDeviceUtils(type).remove(id);
			} catch (e) {
				console.error(e);
			}
		},
		async editCharger() {
			const charger = this.chargers.find((c) => c.name === this.values.charger);
			const result = await openModal("charger", {
				id: charger?.id,
				type: this.loadpointType || undefined,
			});
			if (result.action === "added" && result.name) {
				const instantCreate = this.isNew && !this.values.charger;
				this.values.charger = result.name;
				if (instantCreate) {
					await this.create();
				}
			} else if (result.action === "removed") {
				this.values.charger = "";
			}
		},
		addTemperatureTariff() {
			openModal("tariff", { type: "temperature" });
		},
		async editMeter() {
			const meter = this.meters.find((m) => m.name === this.values.meter);
			const result = await openModal("meter", {
				id: meter?.id,
				type: "charge",
			});
			if (result.action === "added" && result.name) {
				this.values.meter = result.name;
			} else if (result.action === "removed") {
				this.values.meter = "";
			}
		},
		// number fields bind lazily, keep the hint live
		updateExpectedPower(event: Event) {
			const value = (event.target as HTMLInputElement).value;
			if (value !== "") {
				this.expectedPower = Number(value);
			}
		},
		async editTempSensor() {
			const tempSensor = this.tempSensors.find((t) => t.name === this.values.tempSensor);
			const result = await openModal("tempsensor", { id: tempSensor?.id });
			if (result.action === "added" && result.name) {
				this.values.tempSensor = result.name;
			} else if (result.action === "removed") {
				this.values.tempSensor = "";
			}
		},
		updatePhases() {
			const { phasesConfigured } = this.values;
			if (this.chargerIsSinglePhase) {
				this.values.phasesConfigured = 1;
				return;
			}
			if (this.chargerSupports1p3p && this.isNew) {
				this.values.phasesConfigured = 0; // automatic
				return;
			}
			if (!this.chargerSupports1p3p && phasesConfigured === 0) {
				this.values.phasesConfigured = 3; // no automatic switching, default to 3-phase
				return;
			}
		},
		selectType(type: LoadpointType) {
			replaceModal("loadpoint", { id: this.id, type });
		},
	},
};
</script>
<style scoped>
.container {
	margin-left: calc(var(--bs-gutter-x) * -0.5);
	margin-right: calc(var(--bs-gutter-x) * -0.5);
	padding-right: 0;
}
.addButton {
	min-height: auto;
}
h6 {
	margin-top: 4rem;
}
.power-hint {
	/* fits "≈ 11.1 kW", keeps input width stable */
	min-width: 9ch;
}
</style>
