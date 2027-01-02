<template>
	<div v-if="icons" class="d-flex flex-wrap">
		<div
			v-for="{ key } in selectOptions"
			v-show="key === value || selectMode"
			:key="key ?? undefined"
			class="me-2 mb-2"
		>
			<input
				:id="`icon_${key}`"
				v-model="value"
				type="radio"
				:class="selectMode ? 'btn-check' : 'd-none'"
				:name="property"
				:value="key"
				:disabled="disabled"
				@click="toggleSelectMode"
			/>
			<label
				class="btn btn-outline-secondary"
				:class="key === value ? 'active' : ''"
				:for="`icon_${key}`"
			>
				<VehicleIcon v-if="key" :name="key as string" />
				<shopicon-regular-minus v-else></shopicon-regular-minus>
			</label>
		</div>
		<div v-if="!selectMode" class="me-2 mb-2 d-flex align-items-end">
			<a :id="id" class="text-muted" href="#" @click.prevent="toggleSelectMode">
				{{ $t("config.icon.change") }}
			</a>
		</div>
	</div>
	<SelectGroup
		v-else-if="boolean"
		:id="id"
		v-model="value as boolean"
		class="w-50"
		equal-width
		transparent
		:aria-label="label"
		:options="[
			{ value: false, name: $t('config.options.boolean.no') },
			{ value: true, name: $t('config.options.boolean.yes') },
		]"
		:disabled="disabled"
	/>
	<select
		v-else-if="select"
		:id="id"
		v-model="value"
		class="form-select"
		:class="inputClasses"
		:required="required"
		:disabled="disabled"
	>
		<option v-if="!required || !modelValue" value="" :disabled="disabled">---</option>
		<template v-for="({ key, name }, idx) in selectOptions">
			<option
				v-if="key !== null && name !== null"
				:key="key"
				:value="key"
				:disabled="disabled"
			>
				{{ name }}
			</option>
			<option v-else :key="idx" disabled>─────</option>
		</template>
	</select>
	<textarea
		v-else-if="textarea"
		:id="id"
		v-model="value as string"
		class="form-control"
		:class="inputClasses"
		:type="inputType"
		:placeholder="effectivePlaceholder"
		:required="required"
		:rows="textareaRows"
		:disabled="disabled"
	/>
	<PropertyDeviceField
		v-else-if="device"
		:id="id as string"
		v-model="value as string"
		:property="property as string"
		:device-class="deviceClass as DeviceType"
		:usage="usage"
		:has-device-error="hasDeviceError"
		:required="required"
	/>
	<PropertyZonesField
		v-else-if="zones"
		:id="id"
		v-model="value as Zone[]"
		:currency="currency"
		:valueLabel="zonesValueLabel"
	/>
	<Combobox
		v-else-if="combobox"
		:id="id as string"
		v-model="value as string"
		:options="serviceValues as ServiceOption[]"
		:placeholder="effectivePlaceholder"
		:required="required"
		:pattern="patternRegex"
		:title="patternTitle"
		:invalid="invalid"
		:disabled="disabled"
		:loading="serviceLoading"
	/>
	<div v-else class="d-flex" :class="sizeClass">
		<div class="position-relative flex-grow-1 shrinkable">
			<input
				:id="id"
				:value="value"
				:list="datalistId"
				:type="inputType"
				:step="step"
				:placeholder="effectivePlaceholder"
				:required="required"
				:pattern="patternRegex"
				:title="patternTitle"
				:aria-describedby="unitValue ? id + '_unit' : undefined"
				:class="`${datalistId && serviceValues.length > 0 ? 'form-select' : 'form-control'} ${showClearButton ? 'has-clear-button' : ''} ${invalid ? 'is-invalid' : ''} ${endAlign ? 'text-end' : ''}`"
				:style="
					unitValue ? 'border-top-right-radius: 0; border-bottom-right-radius: 0' : null
				"
				:autocomplete="masked || datalistId ? 'off' : undefined"
				:disabled="disabled"
				@change="onFieldChange"
				@input="onFieldInput"
			/>
			<button
				v-if="showClearButton"
				type="button"
				class="form-control-clear"
				:aria-label="$t('config.general.clear')"
				:disabled="disabled"
				@click="value = ''"
			></button>
			<datalist v-if="showDatalist" :id="datalistId">
				<option v-for="v in serviceValues as string[]" :key="v" :value="v">
					{{ v }}
				</option>
			</datalist>
		</div>
		<CustomSelect
			v-if="unitSelectable"
			:id="id + '_unit_select'"
			:options="unitOptions"
			:selected="durationUnit"
			:aria-label="$t('config.form.durationUnit', { label })"
			@change="onUnitChange"
		>
			<span
				:id="id + '_unit'"
				class="input-group-text h-100"
				style="border-top-left-radius: 0; border-bottom-left-radius: 0"
				>{{ unitValue }}</span
			>
		</CustomSelect>
		<span
			v-else-if="unitValue"
			:id="id + '_unit'"
			class="input-group-text"
			style="border-top-left-radius: 0; border-bottom-left-radius: 0"
			>{{ unitValue }}</span
		>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import "@h2d2/shopicons/es/regular/minus";
import {
	CURRENCY,
	type DeviceType,
	type ServiceOption,
	type ServiceValue,
	type Zone,
} from "@/types/evcc";
import VehicleIcon from "../VehicleIcon";
import SelectGroup from "../Helper/SelectGroup.vue";
import CustomSelect from "../Helper/CustomSelect.vue";
import Combobox from "../Helper/Combobox.vue";
import PropertyZonesField from "./PropertyZonesField.vue";
import PropertyDeviceField from "./PropertyDeviceField.vue";
import formatter from "@/mixins/formatter";
import parseGoDuration, {
	displayFactors,
	durationUnits,
	goDurationUnit,
	toGoDuration,
} from "@/utils/goDuration";

const NS_PER_SECOND = 1000000000;

type ChoiceValue = string | number;

export type FieldValue = ChoiceValue | boolean | object | null | undefined;

interface ChoiceOption {
	key?: ChoiceValue | null;
	name: ChoiceValue | null;
}

export interface FieldPattern {
	Regex?: string;
	Examples?: string[];
}

export default defineComponent({
	name: "PropertyField",
	components: {
		VehicleIcon,
		SelectGroup,
		CustomSelect,
		Combobox,
		PropertyZonesField,
		PropertyDeviceField,
	},
	mixins: [formatter],
	props: {
		id: String,
		property: String,
		masked: Boolean,
		placeholder: String,
		defaultValue: { type: [String, Number, Boolean], default: undefined },
		type: String,
		unit: String,
		// transitional: emit ns numbers, remove once all callers accept duration strings (loadpoint follow-up)
		legacyDuration: Boolean,
		size: String,
		scale: Number,
		required: Boolean,
		invalid: Boolean,
		disabled: Boolean,
		pattern: { type: Object as PropType<FieldPattern>, default: () => ({}) },
		choice: { type: Array as PropType<ChoiceValue[] | ChoiceOption[]>, default: () => [] },
		deviceClass: String as PropType<DeviceType>,
		usage: String,
		hasDeviceError: {
			type: Function as PropType<(type: DeviceType, name: string) => boolean>,
			default: () => false,
		},
		modelValue: [String, Number, Boolean, Object] as PropType<FieldValue>,
		label: String,
		serviceValues: { type: Array as PropType<ServiceValue[]>, default: () => [] },
		serviceLoading: Boolean,
		currency: { type: String as PropType<CURRENCY>, default: CURRENCY.EUR },
		rows: { type: Number },
	},
	emits: ["update:modelValue"],
	data: () => {
		return { selectMode: false, unitOverride: null as string | null };
	},
	watch: {
		combobox() {
			// arriving suggestions replace the input element, keep focus
			const { id } = this;
			if (!id || document.activeElement?.id !== id) return;
			this.$nextTick(() => document.getElementById(id)?.focus());
		},
	},
	computed: {
		patternRegex() {
			return this.pattern.Regex || undefined;
		},
		patternTitle() {
			const examples = this.pattern.Examples || [];
			if (!examples.length) return undefined;
			return examples.join(", ");
		},
		combobox() {
			return typeof this.serviceValues[0] === "object";
		},
		datalistId() {
			return this.serviceValues.length > 0 ? `${this.id}-datalist` : undefined;
		},
		showDatalist() {
			if (!this.datalistId) return false;
			const length = this.serviceValues.length;
			// no values
			if (length === 0) return false;
			// value selected, dont offer single same option again
			// Convert both to strings for comparison to handle number/string type mismatches
			const valueStr = String(this.value ?? "");
			if (
				this.value != null &&
				valueStr !== "" &&
				this.serviceValues.some((v) => String(v) === valueStr)
			) {
				return false;
			}
			return true;
		},
		showClearButton() {
			return this.datalistId && this.value;
		},
		inputType() {
			if (this.masked) {
				return "password";
			}
			if (this.endAlign) {
				return "number";
			}
			return "text";
		},
		sizeClass() {
			if (this.size) {
				return this.size;
			}
			if (this.endAlign || this.chargeModes) {
				return "w-50 w-min-200";
			}
			return "";
		},
		inputClasses() {
			let result = this.sizeClass;
			if (this.invalid) {
				result += " is-invalid";
			}
			if (this.showClearButton) {
				result += " has-clear-button";
			}
			return result;
		},
		endAlign() {
			return ["Int", "Float", "Duration", "PricePerKWh"].includes(this.type ?? "");
		},
		step() {
			if (this.type === "Float" || this.type === "Duration" || this.type === "PricePerKWh") {
				return "any";
			}
			return undefined;
		},
		unitValue() {
			if (this.type === "Duration") {
				return this.fmtDurationUnit(Number(this.value), this.durationUnit);
			}
			if (this.pricePerKWh) {
				return this.pricePerKWhUnit(this.currency);
			}
			if (this.unit) {
				return this.unit;
			}
			return null;
		},
		useLazyBinding() {
			// avoid conversion loop issues
			return this.inputType === "number";
		},
		icons() {
			return this.property === "icon";
		},
		token() {
			return ["accessToken", "refreshToken"].includes(this.property ?? "");
		},
		textarea() {
			return (
				this.rows ||
				this.array ||
				this.token ||
				["identifiers", "formula"].includes(this.property ?? "")
			);
		},
		textareaRows() {
			if (this.rows) return this.rows;
			const autoGrow = this.property === "formula";
			if (autoGrow) {
				const lines = String(this.value ?? "").split("\n").length;
				return Math.max(1, lines);
			}
			return 4;
		},
		boolean() {
			return this.type === "Bool";
		},
		array() {
			return this.type === "List";
		},
		zones() {
			return this.type === "Zones";
		},
		device() {
			return this.type === "Device";
		},
		zonesValueLabel() {
			return this.property === "chargesZones"
				? this.$t("config.tariff.zones.charge")
				: this.$t("config.tariff.zones.price");
		},
		pricePerKWh() {
			return this.type === "PricePerKWh";
		},
		chargeModes() {
			return this.type === "ChargeModes";
		},
		select() {
			return this.choice.length > 0 || this.chargeModes;
		},
		durationFactor() {
			return displayFactors[this.durationUnit] ?? 1;
		},
		durationUnit() {
			return this.unitOverride ?? goDurationUnit(this.modelValue) ?? this.unit ?? "second";
		},
		unitSelectable() {
			return this.type === "Duration" && !this.legacyDuration && !this.disabled;
		},
		unitOptions() {
			return durationUnits.map((value) => ({
				value,
				name: this.fmtDurationUnit(2, value) ?? value,
			}));
		},
		selectOptions(): ChoiceOption[] {
			if (this.chargeModes) {
				return [
					{ key: "off", name: this.$t("main.mode.off") },
					{ key: "smart", name: this.$t("main.mode.smart") },
					{ key: "now", name: this.$t("main.mode.now") },
				];
			}
			// If the valid values are already in the correct format, return them
			if (typeof this.choice[0] === "object") {
				return this.choice as ChoiceOption[];
			}

			let values = [...(this.choice as ChoiceValue[])];

			if (this.icons && !this.required) {
				values = ["", ...values];
			}

			// Otherwise, convert them to the correct format
			return values.map((value) => ({
				key: value,
				name: this.getOptionName(value),
			}));
		},
		effectivePlaceholder() {
			if (this.placeholder) return this.placeholder;
			if (this.defaultValue == null || this.defaultValue === "") return undefined;
			return String(this.toDisplayValue(this.defaultValue));
		},
		value: {
			get(): FieldValue {
				if (this.select && this.modelValue == null) {
					return "";
				}
				return this.toDisplayValue(this.modelValue);
			},
			set(value: FieldValue) {
				let newValue = value;

				if (this.scale) {
					newValue = Number(value) / this.scale;
				}

				if (this.array) {
					newValue = value ? String(value).split("\n") : [];
				}

				if (this.type === "Duration" && typeof newValue === "number") {
					newValue = this.legacyDuration
						? newValue * this.durationFactor * NS_PER_SECOND
						: toGoDuration(newValue, this.durationUnit);
				}

				if (this.pricePerKWh) {
					newValue = Number(value) / this.pricePerKWhDisplayFactor(this.currency);
				}

				// pasted tokens may carry line breaks
				if (this.token && typeof newValue === "string") {
					newValue = newValue.replace(/\s+/g, "");
				}

				this.$emit("update:modelValue", newValue);
			},
		},
	},
	methods: {
		toDisplayValue(raw: FieldValue): FieldValue {
			if (this.scale) {
				return Number(raw) * this.scale;
			}

			if (this.boolean) {
				return raw === "true" || raw === true;
			}

			if (this.array) {
				return Array.isArray(raw) ? raw.join("\n") : "";
			}

			if (this.type === "Duration") {
				const ns = typeof raw === "string" ? parseGoDuration(raw) : raw;
				if (typeof ns === "number") {
					return ns / this.durationFactor / NS_PER_SECOND;
				}
				return "";
			}

			if (this.pricePerKWh) {
				const value = Number(raw) * this.pricePerKWhDisplayFactor(this.currency);
				// Round to 6 decimals to eliminate floating-point errors
				return Math.round(value * 1e6) / 1e6;
			}

			return raw;
		},
		coerceValue(val: string) {
			if (this.inputType === "number") {
				return val === "" ? "" : Number(val);
			}
			return val;
		},
		onUnitChange(e: Event) {
			// read display value before override changes the getter's unit
			const num = this.value;
			this.unitOverride = (e.target as HTMLSelectElement).value;
			if (typeof num === "number") {
				this.$emit("update:modelValue", toGoDuration(num, this.unitOverride));
			}
		},
		onFieldChange(e: Event) {
			const input = e.target as HTMLInputElement;
			// unparsable input (e.g. locale decimal separator mismatch)
			if (input.validity.badInput) return;
			this.value = this.coerceValue(input.value);
		},
		onFieldInput(e: Event) {
			if (!this.useLazyBinding) {
				this.value = this.coerceValue((e.target as HTMLInputElement).value);
			}
		},
		getOptionName(value: ChoiceValue) {
			const translationKey = `config.options.${this.property}.${value || "none"}`;
			return this.$te(translationKey) ? this.$t(translationKey) : value;
		},
		toggleSelectMode() {
			this.$nextTick(() => {
				this.selectMode = !this.selectMode;
			});
		},
	},
});
</script>

<style scoped>
.shrinkable {
	min-width: 0;
}
.w-min-100 {
	min-width: min(100px, 100%);
}
.w-min-150 {
	min-width: min(150px, 100%);
}
.w-min-200 {
	min-width: min(200px, 100%);
}
</style>
