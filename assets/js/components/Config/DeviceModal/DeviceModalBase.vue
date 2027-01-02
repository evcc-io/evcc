<template>
	<GenericModal
		:id="`${name}Modal`"
		ref="modal"
		:title="modalTitle"
		:data-testid="`${name}-modal`"
		:size="modalSize"
		:config-modal-name="name"
		:prevent-dismiss="dirty"
		@open="handleOpen"
		@opened="focusRequestedField"
		@close="handleClose"
		@visibilitychange="handleVisibilityChange"
	>
		<template #header-actions>
			<DeviceInfoButton v-if="id && !hideInfo" :id="id" />
		</template>
		<form ref="form" class="container mx-0 px-0">
			<slot name="pre-content" :values="values"></slot>

			<template v-if="showMainContent">
				<slot name="description" :values="values"></slot>

				<slot name="before-template" :values="values"></slot>

				<TemplateSelector
					v-if="showTemplateSelector"
					ref="templateSelect"
					v-model="templateName"
					:device-type="deviceType"
					:id-prefix="idPrefix"
					:is-new="isNew"
					:product-name="productName"
					:groups="computedTemplateOptions"
					@change="handleTemplateChange"
				>
					<template v-if="$slots['template-action']" #action>
						<slot name="template-action" />
					</template>
					<template v-if="productLink" #footer>
						<div class="form-text evcc-gray">
							{{ $t("config.general.moreInfo") }}
							<a
								:href="productLink"
								class="text-gray"
								target="_blank"
								rel="noopener noreferrer"
								data-testid="device-link"
							>
								{{ productLinkHost }}
							</a>
						</div>
					</template>
				</TemplateSelector>

				<p v-if="showDeprecatedWarning" class="text-danger">
					{{ $t("config.general.typeDeprecated", { type: values.type }) }}
				</p>

				<div v-if="template?.Deprecated" class="alert alert-warning my-4" role="alert">
					{{ $t("config.general.templateDeprecated") }}
				</div>

				<YamlEntry
					v-if="showYamlInput"
					v-model="values.yaml"
					:type="deviceType"
					:error-line="test.errorLine"
				/>

				<div v-else>
					<p v-if="loadingTemplate">{{ $t("config.general.templateLoading") }}</p>
					<i18n-t
						v-if="disabledService"
						:keypath="`config.${disabledService}.disabled`"
						tag="div"
						class="alert alert-warning my-4"
						role="alert"
						scope="global"
					>
						<template #flag>
							<code>--disable-{{ disabledService }}</code>
						</template>
					</i18n-t>
					<SponsorTokenRequired
						v-if="sponsorshipTemplate && !serviceUnavailable"
						:is-sponsor="isSponsor"
					/>
					<RemoteAccessRequired v-if="remoteAccessRequired && !serviceUnavailable" />
					<div v-if="nestingUnsupported" class="alert alert-warning my-4" role="alert">
						{{ $t("config.deviceRef.noNesting") }}
					</div>
					<slot v-if="!serviceUnavailable" name="template-description">
						<Markdown
							v-if="description && (authRequired || !template?.Auth)"
							:markdown="description"
							class="my-4"
						/>
					</slot>

					<div v-if="serviceUnavailable"></div>
					<div v-else-if="authRequired">
						<PropertyEntry
							v-for="param in authNormalParams"
							:id="`${idPrefix}Param${param.Name}`"
							:key="param.Name"
							v-bind="param"
							v-model="values[param.Name]"
							:service-values="serviceValues[param.Name]"
							:service-loading="serviceLoading[param.Name]"
							:currency="currency"
						/>
						<PropertyCollapsible v-if="authAdvancedParams.length">
							<template #advanced>
								<PropertyEntry
									v-for="param in authAdvancedParams"
									:id="`${idPrefix}Param${param.Name}`"
									:key="param.Name"
									v-bind="param"
									v-model="values[param.Name]"
									:service-values="serviceValues[param.Name]"
									:service-loading="serviceLoading[param.Name]"
									:currency="currency"
								/>
							</template>
						</PropertyCollapsible>

						<div v-if="auth.code">
							<hr class="my-5" />
							<AuthCodeDisplay
								:id="`${idPrefix}AuthCode`"
								:code="auth.code"
								:expiry="auth.expiry"
							/>
						</div>

						<div v-if="auth.challenge">
							<hr class="my-5" />
							<AuthChallenge
								:id="`${idPrefix}AuthChallenge`"
								v-model="challengeAnswer"
								:challenge="auth.challenge"
								@submit="submitChallenge"
							/>
						</div>

						<ErrorMessage :error="auth.error" />

						<div
							class="my-4 d-flex align-items-stretch justify-content-sm-between align-items-sm-baseline flex-column-reverse flex-sm-row gap-2"
						>
							<!-- delete / cancel -->
							<button
								v-if="isDeletable"
								type="button"
								class="btn btn-link text-danger align-self-start"
								tabindex="0"
								@click.prevent="handleRemove"
							>
								{{ $t("config.general.delete") }}
							</button>
							<button
								v-else
								type="button"
								class="btn btn-link text-muted align-self-start"
								data-bs-dismiss="modal"
								tabindex="0"
							>
								{{ $t("config.general.cancel") }}
							</button>
							<!-- perform auth -->
							<button
								v-if="auth.challenge"
								type="button"
								class="btn btn-primary"
								:disabled="auth.loading || !challengeAnswer"
								@click="submitChallenge"
							>
								<span
									v-if="auth.loading"
									class="spinner-border spinner-border-sm me-2"
									role="status"
									aria-hidden="true"
								></span>
								{{ $t("authProviders.challenge.submit") }}
							</button>
							<AuthConnectButton
								v-else
								:provider-url="auth.providerUrl ?? undefined"
								:loading="auth.loading"
								@prepare="checkAuthStatus"
								@external-click="stashValues"
							/>
						</div>
					</div>
					<div v-else>
						<slot name="after-template-info" :values="values"></slot>

						<div v-if="!hideTemplateFields && !nestingUnsupported">
							<Modbus
								v-if="modbus"
								v-model:modbus="values['modbus']"
								v-model:id="values['id']"
								v-model:host="values['host']"
								v-model:port="values['port']"
								v-model:device="values['device']"
								v-model:baudrate="values['baudrate']"
								v-model:comset="values['comset']"
								component-id="device"
								:defaultId="modbusDefaultId"
								:defaultComset="modbus.Comset"
								:defaultBaudrate="modbus.Baudrate"
								:defaultPort="modbus.Port"
								:capabilities="modbusCapabilities"
								:hostServiceValues="serviceValues['host']"
								:hostServiceLoading="serviceLoading['host']"
							/>

							<PropertyEntry
								v-for="param in normalParams"
								:id="`${idPrefix}Param${param.Name}`"
								:key="param.Name"
								v-bind="param"
								:has-device-error="hasDeviceError"
								v-model="values[param.Name]"
								:service-values="serviceValues[param.Name]"
								:service-loading="serviceLoading[param.Name]"
								:currency="currency"
							/>

							<PropertyCollapsible :expanded="focusAdvanced">
								<template v-if="advancedParams.length || modbus" #advanced>
									<ModbusAdvanced
										v-if="modbus"
										v-model:delay="values['delay']"
										v-model:timeout="values['timeout']"
										v-model:tls="values['tls']"
										v-model:insecure="values['insecure']"
										v-model:clientcert="values['clientcert']"
										v-model:clientkey="values['clientkey']"
										:show-tls="values['modbus'] === 'tcpip'"
										component-id="device"
									/>
									<PropertyEntry
										v-for="param in advancedParams"
										:id="`${idPrefix}Param${param.Name}`"
										:key="param.Name"
										v-bind="param"
										:has-device-error="hasDeviceError"
										v-model="values[param.Name]"
										:service-values="serviceValues[param.Name]"
										:service-loading="serviceLoading[param.Name]"
										:currency="currency"
									/>
								</template>
								<template v-if="$slots['collapsible-more']" #more>
									<slot name="collapsible-more" :values="values"></slot>
								</template>
							</PropertyCollapsible>
						</div>
					</div>
				</div>

				<slot name="before-actions" :values="values"></slot>

				<DeviceModalActions
					v-if="showActions"
					:is-deletable="isDeletable"
					:is-disabled="isDisabled"
					:can-disable="canDisable"
					:test-state="test"
					:is-saving="saving"
					:is-loading="loadingTemplate"
					:is-succeeded="succeeded"
					:is-new="isNew"
					:sponsor-token-required="sponsorTokenRequired"
					:currency="currency"
					:usage="tagsUsage"
					@save="handleSave"
					@remove="handleRemove"
					@test="runTest"
					@disable="handleDisable"
				>
					<template #before-test>
						<AdminPasswordPrompt
							v-if="adminPasswordRequired"
							v-model:password="adminPasswordValue"
							:invalid="adminPasswordInvalid"
						/>
					</template>
					<template #after-test>
						<slot name="after-test" :values="values"></slot>
					</template>
				</DeviceModalActions>
			</template>
		</form>
		<slot name="post-content" :values="values"></slot>
	</GenericModal>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import GenericModal from "../../Helper/GenericModal.vue";
import DeviceInfoButton from "./DeviceInfoButton.vue";
import { closeModal, isNestedIn, isTopModal, getModal, type ModalResult } from "@/configModal";
import { remember } from "@/onboarding";
import ErrorMessage from "../../Helper/ErrorMessage.vue";
import PropertyEntry from "../PropertyEntry.vue";
import PropertyCollapsible from "../PropertyCollapsible.vue";
import Modbus from "./Modbus.vue";
import ModbusAdvanced from "./ModbusAdvanced.vue";
import DeviceModalActions from "./Actions.vue";
import Markdown from "../Markdown.vue";
import SponsorTokenRequired from "./SponsorTokenRequired.vue";
import RemoteAccessRequired from "./RemoteAccessRequired.vue";
import TemplateSelector, { type TemplateGroup } from "./TemplateSelector.vue";
import YamlEntry from "./YamlEntry.vue";
import AuthCodeDisplay from "../AuthCodeDisplay.vue";
import AuthChallenge from "../AuthChallenge.vue";
import AuthConnectButton from "../AuthConnectButton.vue";
import { initialTestState, performTest } from "../utils/test";
import { reportValidityInModal } from "../utils/reportValidityInModal";
import { initialAuthState, prepareAuthLogin, submitAuthChallenge } from "../utils/authProvider";
import { popAuthValues, stashAuthValues } from "@/utils/authStash";
import AdminPasswordPrompt from "@/components/Auth/AdminPasswordPrompt.vue";
import deepEqual from "@/utils/deepEqual";
import sleep from "@/utils/sleep";
import { ConfigType } from "@/types/evcc";
import type { DeviceType, ServiceValue, Timeout } from "@/types/evcc";
import { CURRENCY } from "@/types/evcc";
import {
	handleError,
	type DeviceValues,
	type Template,
	type TemplateParam,
	type Product,
	type ModbusParam,
	type ModbusCapability,
	type ApiData,
	type AutoFilled,
	applyDefaultsFromTemplate,
	createDeviceUtils,
	createServiceEndpoints,
	fetchServiceValues,
	serviceDefaults,
	ADMIN_PASSWORD_REQUIRED,
} from "./index";

const CUSTOM_FIELDS = ["modbus"];

export default defineComponent({
	name: "DeviceModalBase",
	components: {
		GenericModal,
		DeviceInfoButton,
		ErrorMessage,
		PropertyEntry,
		PropertyCollapsible,
		Modbus,
		ModbusAdvanced,
		DeviceModalActions,
		Markdown,
		SponsorTokenRequired,
		RemoteAccessRequired,
		TemplateSelector,
		YamlEntry,
		AuthCodeDisplay,
		AuthChallenge,
		AuthConnectButton,
		AdminPasswordPrompt,
	},
	props: {
		deviceType: { type: String as PropType<DeviceType>, required: true },
		id: Number as PropType<number | undefined>,
		name: String,
		isSponsor: Boolean,
		remoteEnabled: Boolean,
		disabledServices: { type: Array as PropType<string[]>, default: () => [] },
		// Computed/derived props that must be provided by parent
		modalTitle: { type: String, required: true },
		initialValues: { type: Object as PropType<DeviceValues>, required: true },
		customFields: { type: Array as PropType<string[]>, default: () => CUSTOM_FIELDS },
		// Optional: whether to show main content (for multi-step modals like MeterModal)
		showMainContent: { type: Boolean, default: true },
		// Optional: usage parameter for loadProducts (e.g., meter type: "pv", "battery", "aux", "ext")
		usage: String,
		// Optional: usage for test result labels
		tagsUsage: String,
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
		// Optional: custom product name computation
		getProductName: Function as PropType<
			(values: DeviceValues, templateName: string | null) => string
		>,
		// Optional: custom API data transformation
		transformApiData: Function as PropType<(data: ApiData, values: DeviceValues) => ApiData>,
		// Optional: custom template parameter filtering
		filterTemplateParams: Function as PropType<(params: TemplateParam[]) => TemplateParam[]>,
		// Optional: custom defaults application
		applyCustomDefaults: Function as PropType<
			(template: Template | null, values: DeviceValues) => void
		>,
		// Optional: array of field names to preserve when template changes
		preserveOnTemplateChange: Array as PropType<string[]>,
		// Optional: determine if YAML input should be shown
		isYamlInputType: Function as PropType<(type: ConfigType) => boolean>,
		// Optional: determine if a config type is deprecated
		isTypeDeprecated: Function as PropType<(type: ConfigType) => boolean>,
		// Optional: provide template options from parent (to avoid circular dependency)
		provideTemplateOptions: Function as PropType<(products: Product[]) => TemplateGroup[]>,
		// Optional: handle template change (receives selected value and values, allows setting values.yaml)
		onTemplateChange: Function as PropType<(value: string, values: DeviceValues) => void>,
		// Optional: default template to select when opening modal for new devices
		defaultTemplate: String,
		// Optional: callback after configuration is loaded (receives values)
		onConfigurationLoaded: Function as PropType<(values: DeviceValues) => void>,
		// Optional: external template selection control (for parent to reset template)
		externalTemplate: String as PropType<string | null>,
		// Optional: hide template fields, e.g. because ocpp step was not completed
		hideTemplateFields: { type: Boolean, default: false },
		// Optional: keep modal open after a remove (singletons want to re-enter create mode)
		keepOpenOnRemove: { type: Boolean, default: false },
		// Optional: hide the bottom-right delete button (e.g. when delete is offered inline)
		hideDelete: { type: Boolean, default: false },
		// Optional: hide the info button in the header (e.g. for singleton devices like hems)
		hideInfo: { type: Boolean, default: false },
		// Optional: hide the bottom-middle disable button
		hideDisable: { type: Boolean, default: false },
		hasDeviceError: {
			type: Function as PropType<(type: DeviceType, name: string) => boolean>,
			default: () => false,
		},
	},
	emits: [
		"added",
		"updated",
		"removed",
		"disable",
		"open",
		"close",
		"template-changed",
		"update:externalTemplate",
		"reset",
	],
	data() {
		return {
			isModalVisible: false,
			products: [] as Product[],
			templateName: null as string | null,
			template: null as Template | null,
			saving: false,
			auth: initialAuthState(),
			checkedAuthValues: null as Record<string, any> | null,
			challengeAnswer: "",
			succeeded: false,
			loadingTemplate: false,
			values: { ...this.initialValues } as DeviceValues,
			baseline: JSON.stringify({ ...this.initialValues }),
			test: initialTestState(),
			// payload of the running test, to notice edits made meanwhile
			testedData: "",
			// changes on close, tells whether a late response still belongs to the open device
			session: 0,
			serviceValues: {} as Record<string, ServiceValue[]>,
			serviceValuesTimer: null as Timeout | null,
			// params whose service announced more values
			serviceLoading: {} as Record<string, boolean>,
			autoFilled: {} as Record<string, AutoFilled>,
			adminPasswordValue: "",
			adminPasswordRequired: false,
			adminPasswordInvalid: false,
			coveredByNested: false,
			savedConfig: {} as Record<string, any>,
			configRequest: 0,
			authRequest: 0,
		};
	},
	computed: {
		idPrefix(): string {
			return this.name || this.deviceType;
		},
		device() {
			return createDeviceUtils(this.deviceType);
		},
		dirty(): boolean {
			return JSON.stringify(this.values) !== this.baseline;
		},
		modalSize(): string | undefined {
			return this.showYamlInput ? "xl" : undefined;
		},
		computedTemplateOptions() {
			if (this.provideTemplateOptions) {
				return this.provideTemplateOptions(this.products);
			}
			return [];
		},
		templateParams() {
			const params = this.template?.Params || [];
			const filtered = params.filter(
				(p) =>
					!this.customFields.includes(p.Name) &&
					(p.Usages ? p.Usages.includes(this.deviceType as any) : true)
			);

			// Allow parent to customize parameter filtering (passes all params for full control)
			if (this.filterTemplateParams) {
				return this.filterTemplateParams(params);
			}

			return filtered;
		},
		authParams() {
			const { params = [] } = this.template?.Auth ?? {};
			return this.templateParams.filter((p) => params.includes(p.Name));
		},
		authNormalParams() {
			return this.authParams.filter((p: TemplateParam) => !p.Advanced && !p.Deprecated);
		},
		authAdvancedParams() {
			return this.authParams.filter((p: TemplateParam) => p.Advanced || p.Deprecated);
		},
		normalParams() {
			return this.templateParams.filter((p) => !this.isAdvancedParam(p));
		},
		advancedParams() {
			return this.templateParams.filter((p) => this.isAdvancedParam(p));
		},
		focusParam(): string | undefined {
			return this.name ? getModal(this.name)?.focus : undefined;
		},
		focusAdvanced(): boolean {
			return this.advancedParams.some((p) => p.Name === this.focusParam);
		},
		visibleParams() {
			return this.authRequired ? this.authParams : this.templateParams;
		},
		serviceParams(): TemplateParam[] {
			if (!this.modbus) return this.visibleParams;
			// modbus host is not a regular param
			const host = { Name: "host", Service: "network/hosts?template={template}" };
			return [...this.visibleParams, host as TemplateParam];
		},
		serviceRequests(): Record<string, string> {
			const values = {
				...this.modbusDefaults,
				...this.values,
				template: this.templateName,
			};
			return Object.fromEntries(
				createServiceEndpoints(this.serviceParams).map(({ name, url }) => [
					name,
					url(values),
				])
			);
		},
		modbus(): ModbusParam | undefined {
			const params = this.template?.Params || [];
			return (params as ModbusParam[]).find((p) => p.Name === "modbus");
		},
		modbusCapabilities() {
			return (this.modbus?.Choice || []) as ModbusCapability[];
		},
		modbusDefaultId(): number | undefined {
			if (!this.modbus) return undefined;
			// a default of 0 is omitted by the api
			return Number(this.modbus.ID ?? 0);
		},
		modbusDefaults() {
			return {
				id: this.modbusDefaultId,
				comset: this.modbus?.Comset,
				baudrate: this.modbus?.Baudrate,
				port: this.modbus?.Port,
			};
		},
		description() {
			return this.template?.Requirements?.Description;
		},
		productName(): string {
			if (this.getProductName) {
				return this.getProductName(this.values, this.templateName);
			}
			return this.values.deviceProduct || this.templateName || "";
		},
		productLink(): string | undefined {
			const matching = this.products.filter((p) => p.template === this.templateName);
			const product = matching.find((p) => p.name === this.productName) ?? matching[0];
			return product?.link || this.template?.Link;
		},
		productLinkHost(): string {
			try {
				return new URL(this.productLink!).hostname.replace(/^www\./, "");
			} catch {
				return "";
			}
		},
		sponsorshipTemplate(): boolean {
			const requirements = this.template?.Requirements;
			return !!requirements?.EVCC?.includes("sponsorship");
		},
		sponsorTokenRequired(): boolean {
			return this.sponsorshipTemplate && !this.isSponsor;
		},
		remoteAccessRequired(): boolean {
			const requirements = this.template?.Requirements;
			return !!requirements?.EVCC?.includes("remoteaccess") && !this.remoteEnabled;
		},
		disabledService(): string | undefined {
			return this.template?.Protocols?.find((p) => this.disabledServices.includes(p));
		},
		// existing devices stay editable so they can be removed
		serviceUnavailable(): boolean {
			return !!this.disabledService && this.isNew;
		},
		apiData(): ApiData {
			let data: ApiData = {
				...this.modbusDefaults,
				...this.values,
			};
			if (this.values.type === ConfigType.Template && this.templateName) {
				data["template"] = this.templateName;
			} else {
				// Remove template field if not using template type or if no template selected
				delete data["template"];
			}
			if (this.showYamlInput) {
				// Icon is extracted from yaml on GET for UI purpose only. Don't write it back.
				delete data["icon"];
			}

			// Remove modbus field if current template doesn't have modbus parameter
			if (!this.modbus) {
				delete data["modbus"];
			}

			for (const p of this.templateParams.filter((p) => p.Readonly)) {
				delete data[p.Name];
			}

			// Allow parent to transform API data
			if (this.transformApiData) {
				data = this.transformApiData(data, this.values);
			}

			return data;
		},
		isNew() {
			return this.id === undefined;
		},
		stashKey(): string {
			return `${this.deviceType}:${this.id ?? "new"}`;
		},
		isDeletable() {
			return !this.isNew && !this.hideDelete;
		},
		isDisabled() {
			return Boolean(this.values.deviceDisable);
		},
		canDisable(): boolean {
			return !isNestedIn("loadpoint") && !this.hideDisable;
		},
		// the modal stack holds one nested instance per device type
		nestingUnsupported(): boolean {
			const nested = this.name !== this.deviceType && !!getModal(this.deviceType);
			return (
				nested &&
				this.templateParams.some(
					(p: TemplateParam) => p.Type === "Device" && p.Class === this.deviceType
				)
			);
		},
		showActions() {
			// explicitly hide template fields (ocpp step 1)
			if (this.hideTemplateFields || this.nestingUnsupported || this.serviceUnavailable) {
				return false;
			}
			// yaml input type
			if (this.showYamlInput) {
				return true;
			}
			// template selected and no auth prerequisit
			if (this.templateName && !this.authRequired) {
				return true;
			}
			return false;
		},
		showYamlInput() {
			return this.isYamlInputTypeByValue(this.values.type);
		},
		showTemplateSelector() {
			return this.computedTemplateOptions.length > 0;
		},
		showDeprecatedWarning() {
			return this.isTypeDeprecated && this.isTypeDeprecated(this.values.type);
		},
		authRequired() {
			return this.template?.Auth && !this.auth.ok;
		},
		authValuesMissing() {
			return this.authParams
				.filter((p: TemplateParam) => p.Required && !p.Readonly)
				.some((p: TemplateParam) => !this.values[p.Name]);
		},
		authValues() {
			return Object.fromEntries(
				this.authParams
					.filter((p: TemplateParam) => !p.Readonly)
					.map((p: TemplateParam) => [p.Name, this.values[p.Name]])
			);
		},
		authKey(): string {
			return JSON.stringify([this.id, this.templateName, this.authValues]);
		},
	},
	watch: {
		isModalVisible(visible) {
			if (visible) {
				if (this.coveredByNested) {
					// was just hidden by a nested modal, it wasn't actually reopened
					this.coveredByNested = false;
					// the nested modal may have changed service results, e.g. enabled remote access
					this.updateServiceValues();
					return;
				}
				this.templateName =
					this.isNew && this.defaultTemplate ? this.defaultTemplate : null;
				this.reset();
				this.test = initialTestState();
				this.succeeded = false;
				this.loadProducts();
				if (this.id !== undefined) {
					this.loadConfiguration();
				} else {
					// For new devices, apply defaults immediately (e.g., default icons based on meter type)
					this.applyDefaults();
					this.restoreStash();
				}
			} else {
				// check whether we were just hidden (child modal open) or actually closed
				this.coveredByNested = !!this.name && isNestedIn(this.name);
			}
		},
		// type picked after opening (e.g. tariff chooser) brings its own default
		defaultTemplate(value) {
			if (this.isModalVisible && this.isNew && value && !this.templateName) {
				this.templateName = value;
			}
		},
		id(newVal, oldVal) {
			if (!this.isModalVisible) return;
			// id arrived after open (async lookup) → load existing device
			if (newVal !== undefined && oldVal === undefined) {
				this.loadConfiguration();
				return;
			}
			// id removed while modal stays open → reset to create mode
			if (newVal === undefined && oldVal !== undefined) {
				this.reset();
				this.templateName = null;
				this.succeeded = false;
			}
		},
		template() {
			this.$nextTick(this.focusRequestedField);
		},
		templateName(newValue, oldValue) {
			// Sync back to parent if using externalTemplate
			if (this.externalTemplate !== undefined && newValue !== this.externalTemplate) {
				this.$emit("update:externalTemplate", newValue);
			}

			// Reset values when template changes (except on initial load or when switching to YAML input)
			// YAML input types set values.type and values.yaml in handleTemplateChange callback
			if (oldValue != null) {
				if (this.preserveOnTemplateChange) {
					const preserved: Record<string, any> = {};
					this.preserveOnTemplateChange.forEach((field) => {
						preserved[field] = this.values[field];
					});
					this.reset();
					this.preserveOnTemplateChange.forEach((field) => {
						this.values[field] = preserved[field];
					});
				} else {
					this.reset();
				}
			}

			const isYamlInput = this.isYamlInputTypeByValue(newValue as ConfigType);
			if (isYamlInput) {
				this.template = null;
				this.loadingTemplate = false;
			} else {
				this.loadTemplate();
			}

			this.updateServiceValues();
		},
		usage() {
			// Reload products when usage changes (e.g., meter type selection)
			this.loadProducts();
			// Apply defaults when usage changes (e.g., set default icon for meter type)
			this.applyDefaults();
		},
		externalTemplate(newValue) {
			// Allow parent to control template selection
			if (newValue !== this.templateName) {
				this.templateName = newValue;
			}
		},
		showMainContent(visible) {
			// When main content becomes visible (e.g., meter type selected in MeterModal),
			// apply defaults like icon based on type
			if (visible) {
				this.applyDefaults();
			}
		},
		values: {
			handler() {
				// a prior test result no longer matches the edited config:
				// revert "Save anyway" back to "Validate & save"
				const { isError, isSuccess, isRunning } = this.test;
				if (isRunning) {
					if (JSON.stringify(this.apiData) !== this.testedData) {
						// nothing gets saved, tell why
						const error = this.$t("config.validation.outdated");
						this.test = { ...initialTestState(), error };
					}
				} else if (isError || isSuccess) {
					this.test = initialTestState();
				}
				this.adminPasswordRequired = false;
				this.adminPasswordInvalid = false;
				this.trackAutoFilled();
				this.updateServiceValues();
			},
			deep: true,
		},
		serviceParams() {
			this.trackAutoFilled();
		},
		adminPasswordValue() {
			this.adminPasswordInvalid = false;
		},
		authValues: {
			handler() {
				if (this.authRequired) {
					this.resetAuthStatus();
				}
			},
			deep: true,
		},
		authRequired() {
			// update on auth state change
			this.updateServiceValues();
		},
		"auth.challenge"() {
			// a wrong answer comes back as a fresh challenge
			this.challengeAnswer = "";
		},
		challengeAnswer() {
			// outdated errors must not persist while typing
			this.auth.error = null;
		},
	},
	methods: {
		reset() {
			this.values = { ...this.initialValues } as DeviceValues;
			this.savedConfig = {};
			this.autoFilled = {};
			this.test = initialTestState();
			this.resetAuthStatus();
			this.rebaseline();
			this.$emit("reset");
		},
		// the provider login may return in a new tab, keep the entered values across it
		stashValues() {
			stashAuthValues(this.stashKey, this.templateName, this.values);
		},
		restoreStash() {
			const stash = popAuthValues(this.stashKey);
			if (!stash) return;
			this.templateName = stash.templateName;
			this.values = { ...stash.values } as DeviceValues;
		},
		// copy fields of the login step are only kept for reference afterwards
		isAdvancedParam(p: TemplateParam): boolean {
			return !!(p.Advanced || p.Deprecated || (p.Readonly && this.authParams.includes(p)));
		},
		rebaseline() {
			this.baseline = JSON.stringify(this.values);
		},
		async loadConfiguration() {
			const { id } = this;
			const request = ++this.configRequest;
			// the modal may have been reopened in the meantime
			const isStale = () => id !== this.id || request !== this.configRequest;
			try {
				const device = await this.device.load(id!);
				if (isStale()) return;
				this.values = device.config;
				this.savedConfig = { ...device.config };
				this.autoFilled = {};
				// convert structure to flat list
				// TODO: adjust GET response to match POST/PUT formats
				this.values.type = device.type;
				this.values.deviceProduct = device.deviceProduct;
				if (device.deviceTitle !== undefined) {
					this.values.deviceTitle = device.deviceTitle;
				}
				if (device.deviceIcon !== undefined) {
					this.values.deviceIcon = device.deviceIcon;
				}
				if (device.deviceDisable !== undefined) {
					this.values.deviceDisable = device.deviceDisable;
				}
				this.applyDefaults();
				this.templateName = this.values.template;

				// Allow parent to handle post-load logic
				if (this.onConfigurationLoaded) {
					this.onConfigurationLoaded(this.values);
				}
				this.rebaseline();
			} catch (e) {
				console.error(e);
			}
			if (isStale()) return;
			this.restoreStash();
			this.checkAuthStatus();
		},
		applyDefaults() {
			// late-arriving defaults must not mark a clean form dirty
			const wasClean = !this.dirty;
			applyDefaultsFromTemplate(this.templateParams, this.values);

			// Allow parent to apply custom defaults
			if (this.applyCustomDefaults) {
				this.applyCustomDefaults(this.template, this.values);
			}
			if (wasClean) {
				this.rebaseline();
			}
		},
		async loadProducts() {
			if (!this.isModalVisible) {
				return;
			}
			const { usage } = this;
			try {
				const products = await this.device.loadProducts(this.$i18n?.locale, usage);
				// another usage may have been selected in the meantime
				if (usage !== this.usage) return;
				this.products = products;
			} catch (e) {
				console.error(e);
			}
		},
		async loadTemplate() {
			this.template = null;
			this.loadingTemplate = false;
			const { templateName } = this;
			if (!templateName || this.showYamlInput) return;
			this.loadingTemplate = true;
			try {
				const template = await this.device.loadTemplate(templateName, this.$i18n?.locale);
				// another template may have been selected in the meantime
				if (templateName !== this.templateName) return;
				this.template = template;
				this.applyDefaults();
				this.checkAuthStatus();
			} catch (e) {
				console.error(e);
			}
			this.loadingTemplate = false;
		},
		// values of a device saved earlier in this session (e.g. hybrid inverter as battery, now as pv);
		// template defaults only fill gaps, so this survives the template loading afterwards
		async prefill(values: Record<string, any>) {
			this.templateName = values["template"];
			await this.$nextTick(); // the template watcher resets the form first
			Object.assign(this.values, values);
			this.rebaseline();
		},
		resetAuthStatus() {
			this.checkedAuthValues = null;
			this.auth = initialAuthState();
		},
		async checkAuthStatus() {
			this.resetAuthStatus();

			// no auth required
			if (!this.template?.Auth) return;

			// trigger browser validation
			if (this.$refs["form"]) {
				if (!reportValidityInModal(this.$refs["form"] as HTMLFormElement)) {
					return;
				}
			}

			// validate data
			if (this.authValuesMissing) return;

			const { type } = this.template.Auth;
			// include the template name so the backend can resolve masked fields
			const values = { ...this.authValues, template: this.templateName };
			const { authKey } = this;
			const request = ++this.authRequest;
			this.auth.loading = true;
			const result = await this.device.checkAuth(type, values, this.id);
			// input may have changed or a newer check started in the meantime
			if (authKey !== this.authKey || request !== this.authRequest) return;
			this.checkedAuthValues = { ...this.authValues };
			this.auth.loading = false;
			if (result.success) {
				// login already exists
				this.auth.error = null;
				this.auth.ok = true;
			} else if (result.authId) {
				await this.prepareAuthLogin(result.authId);
			} else {
				// something else failed
				this.auth.error = result.error ?? "unknown error";
			}
		},
		// auth values remain editable after the login, a failed check leads back to step 1
		async verifyChangedAuth(): Promise<boolean> {
			if (this.template?.Auth && !deepEqual(this.authValues, this.checkedAuthValues)) {
				if (
					this.$refs["form"] &&
					!reportValidityInModal(this.$refs["form"] as HTMLFormElement)
				) {
					return false;
				}
				await this.checkAuthStatus();
			}
			return !this.authRequired;
		},
		async prepareAuthLogin(authId: string) {
			await prepareAuthLogin(this.auth, authId);
		},
		async submitChallenge() {
			if (!this.challengeAnswer) return;
			await submitAuthChallenge(this.auth, this.challengeAnswer);
		},
		async create(force = false) {
			if (this.test.isUnknown && !force && !(await this.runTest())) {
				return;
			}

			// persist selected template product
			if (this.template && this.$refs["templateSelect"]) {
				this.values.deviceProduct = (this.$refs["templateSelect"] as any).getProductName();
			}

			// the modal may show another device once the response arrives
			const { session, stashKey, productName, template, apiData } = this;
			const type = this.name && getModal(this.name)?.type;
			this.saving = true;
			try {
				const res = await this.device.create(apiData, force, this.adminPasswordValue);
				this.applySaveState(session, res.status);
				if (res.status === ADMIN_PASSWORD_REQUIRED) return;
				popAuthValues(stashKey);
				remember(this.deviceType, productName, template, apiData);
				await sleep(500);
				this.$emit("added", res.data.name, type);
				await this.closeSession(session, { action: "added", name: res.data.name });
			} catch (e) {
				if (session === this.session) this.saving = false;
				handleError(e, "create failed");
			}
		},
		// true if the test passed and still matches the open device and its values
		async runTest(): Promise<boolean> {
			const { test } = this;
			if (!(await this.verifyChangedAuth()) || test !== this.test) return false;
			this.testedData = JSON.stringify(this.apiData);
			const form = this.$refs["form"] as HTMLFormElement;
			const success = await performTest(test, this.testDevice, form);
			return success && test === this.test;
		},
		async testDevice() {
			const { test } = this;
			const res = await this.device.test(this.id, this.apiData, this.adminPasswordValue);
			if (test === this.test) this.applyAdminPasswordState(res.status);
			return res;
		},
		applySaveState(session: number, status: number) {
			if (session !== this.session) return;
			this.applyAdminPasswordState(status);
			this.saving = false;
			this.succeeded = status !== ADMIN_PASSWORD_REQUIRED;
		},
		async closeSession(session: number, result: ModalResult) {
			if (session === this.session && this.name && isTopModal(this.name)) {
				await closeModal(result);
			}
		},
		// reveal the admin password field when required, flag it invalid if a password was already sent
		applyAdminPasswordState(status: number) {
			this.adminPasswordRequired = status === ADMIN_PASSWORD_REQUIRED;
			this.adminPasswordInvalid =
				status === ADMIN_PASSWORD_REQUIRED && !!this.adminPasswordValue;
		},
		async update(force = false) {
			if (this.test.isUnknown && !force && !(await this.runTest())) {
				return;
			}
			const { session, stashKey } = this;
			this.saving = true;
			try {
				const res = await this.device.update(
					this.id!,
					this.apiData,
					force,
					this.adminPasswordValue
				);
				this.applySaveState(session, res.status);
				if (res.status === ADMIN_PASSWORD_REQUIRED) return;
				popAuthValues(stashKey);
				await sleep(500);
				this.$emit("updated");
				await this.closeSession(session, { action: "updated" });
			} catch (e) {
				if (session === this.session) this.saving = false;
				console.error("update failed", e);
				handleError(e, "update failed");
			}
		},
		async remove() {
			const { session } = this;
			try {
				await this.device.remove(this.id!);
				this.$emit("removed");
				if (this.keepOpenOnRemove) {
					return;
				}
				await this.closeSession(session, { action: "removed" });
			} catch (e) {
				handleError(e, "remove failed");
			}
		},
		async handleDisable(disable: boolean) {
			if (this.id === undefined) return;
			this.$emit("disable", { id: this.id, disable });
			await closeModal();
		},
		// bootstrap moves focus to the modal once it is shown, so this runs again on opened
		focusRequestedField() {
			if (!this.focusParam || !this.isModalVisible) return;
			document.getElementById(`${this.idPrefix}Param${this.focusParam}`)?.focus();
		},
		handleOpen() {
			this.isModalVisible = true;
			this.$emit("open");
			this.adminPasswordRequired = false;
			this.adminPasswordInvalid = false;
		},
		handleClose() {
			this.$emit("close");
			this.isModalVisible = false;
			// a validation in progress, including its login check, must not save anything
			if (this.test.isUnknown || this.test.isRunning) this.test = initialTestState();
			if (this.name && isNestedIn(this.name)) return;
			// a device that is being saved keeps its nested devices
			if (!this.succeeded && !this.saving) {
				this.removeUnsavedDevices();
			}
			this.session++;
			this.saving = false;
		},
		async removeUnsavedDevices() {
			for (const param of this.templateParams) {
				const name = this.values[param.Name];
				if (param.Type !== "Device" || !param.Class || typeof name !== "string") continue;
				if (!name.startsWith("db:") || this.savedConfig[param.Name] === name) continue;
				try {
					await createDeviceUtils(param.Class).remove(parseInt(name.slice(3)));
				} catch (e) {
					console.error(e);
				}
			}
		},
		handleTemplateChange(value: string | null) {
			// ensure this triggers after tempateName watcher
			this.$nextTick(() => {
				if (this.onTemplateChange && value !== null) {
					this.onTemplateChange(value, this.values);
				}
			});
		},
		handleSave(force: boolean) {
			if (this.isNew) {
				this.create(force);
			} else {
				this.update(force);
			}
		},
		handleRemove() {
			this.remove();
		},
		handleVisibilityChange() {
			// a pending challenge must survive the user looking something up in another tab
			if (this.auth.challenge) return;
			this.checkAuthStatus();
		},
		isYamlInputTypeByValue(value: ConfigType): boolean {
			if (this.isYamlInputType) {
				return this.isYamlInputType(value);
			}
			return value === ConfigType.Custom;
		},
		async updateServiceValues() {
			if (this.serviceValuesTimer) {
				clearTimeout(this.serviceValuesTimer);
			}
			const timer = setTimeout(async () => {
				const loading: Record<string, boolean> = {};
				let retryAfter = 0;
				// Fetch only visible params to prevent premature auth instance creation
				const requests = this.serviceRequests;
				const serviceValues = await fetchServiceValues(
					this.deviceType,
					this.serviceParams,
					{ ...this.modbusDefaults, ...this.values, template: this.templateName },
					(name, seconds) => {
						loading[name] = true;
						retryAfter = seconds;
					}
				);
				// outdated, a newer update is on its way
				if (this.serviceValuesTimer !== timer) return;
				this.serviceValues = serviceValues;
				this.serviceLoading = loading;
				// values may have been reloaded since the last fetch
				Object.entries(requests).forEach(([name, request]) =>
					this.applyServiceDefault(name, request)
				);
				if (retryAfter) this.retryServiceValues(retryAfter);
			}, 500);
			this.serviceValuesTimer = timer;
		},
		retryServiceValues(seconds: number) {
			if (!this.isModalVisible) return;
			if (this.serviceValuesTimer) {
				clearTimeout(this.serviceValuesTimer);
			}
			this.serviceValuesTimer = setTimeout(this.updateServiceValues, seconds * 1000);
		},
		// runs on every edit, so an outdated value can't be saved while the new read is pending
		trackAutoFilled() {
			Object.entries(this.serviceRequests).forEach(([name, request]) => {
				const current = this.values[name];
				const previous = this.autoFilled[name];
				if (previous?.value && previous.value === current) {
					if (previous.request === request) return;
					delete this.values[name];
					delete this.autoFilled[name];
				} else if (current) {
					this.autoFilled[name] = { request };
				} else if (previous) {
					// cleared by the user, stays empty until the request changes
					this.autoFilled[name] = { request: previous.request };
				}
			});
		},
		applyServiceDefault(paramName: string, request: string) {
			// Auto-apply single service value when field is empty and required
			const values = serviceDefaults(this.serviceValues[paramName]);
			const param = this.templateParams.find((p) => p.Name === paramName);
			const canFill =
				param?.Required &&
				!this.values[paramName] &&
				this.autoFilled[paramName]?.request !== request;
			// single service value only, readonly fields always mirror it
			if (values.length === 1 && (param?.Readonly || canFill)) {
				// debounced auto-fill must not mark a clean form dirty
				const wasClean = !this.dirty;
				this.values[paramName] = values[0];
				this.autoFilled[paramName] = { request, value: values[0] };
				if (wasClean) {
					this.rebaseline();
				}
				// not an edit, must not drop a running validation
				if (this.test.isRunning) {
					this.testedData = JSON.stringify(this.apiData);
				}
			}
		},
	},
});
</script>

<style scoped>
.container {
	margin-left: calc(var(--bs-gutter-x) * -0.5);
	margin-right: calc(var(--bs-gutter-x) * -0.5);
	padding-right: 0;
}
</style>
