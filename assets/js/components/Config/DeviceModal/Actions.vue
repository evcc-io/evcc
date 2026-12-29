<template>
	<div>
		<slot name="before-test"></slot>

		<TestResult
			v-if="Object.keys(testState).length > 0"
			v-bind="testState"
			:sponsor-token-required="sponsorTokenRequired"
			:currency="currency"
			:usage="usage"
			@test="$emit('test')"
		/>

		<slot name="after-test"></slot>

		<div class="mt-4 d-flex justify-content-between align-items-center gap-2">
			<button
				v-if="isDeletable && canDisable"
				type="button"
				class="btn btn-link text-muted"
				tabindex="0"
				@click.prevent="$emit('disable', !isDisabled)"
			>
				{{ isDisabled ? $t("config.general.enable") : $t("config.general.disable") }}
			</button>
			<button
				v-else-if="isDeletable"
				type="button"
				class="btn btn-link text-danger"
				tabindex="0"
				@click.prevent="$emit('remove')"
			>
				{{ $t("config.general.delete") }}
			</button>
			<button
				v-else
				type="button"
				class="btn btn-link text-muted"
				data-bs-dismiss="modal"
				tabindex="0"
			>
				{{ $t("config.general.cancel") }}
			</button>
			<button
				type="submit"
				class="ms-auto flex-shrink-0 text-nowrap"
				:class="buttonClass"
				:disabled="
					testState.isRunning ||
					isLoading ||
					isSaving ||
					isSucceeded ||
					sponsorTokenRequired
				"
				tabindex="0"
				@click.prevent="handleSave"
			>
				<span
					v-if="isSaving"
					class="spinner-border spinner-border-sm me-2"
					role="status"
					aria-hidden="true"
				></span>
				<template v-if="isSucceeded">{{ $t("config.general.saved") }}</template>
				<template v-else>{{ saveButtonLabel }}</template>
			</button>
		</div>
		<button
			v-if="isDeletable && canDisable"
			type="button"
			class="btn btn-link text-danger mt-2"
			tabindex="0"
			@click.prevent="$emit('remove')"
		>
			{{ $t("config.general.delete") }}
		</button>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import type { PropType } from "vue";
import TestResult from "../TestResult.vue";
import { type TestState } from "../utils/test";
import type { CURRENCY } from "@/types/evcc";

export default defineComponent({
	name: "DeviceModalActions",
	components: {
		TestResult,
	},
	props: {
		isDeletable: Boolean as PropType<boolean>,
		isDisabled: Boolean as PropType<boolean>,
		canDisable: { type: Boolean as PropType<boolean>, default: true },
		testState: {
			type: Object as PropType<TestState>,
			default: {},
		},
		isSaving: Boolean as PropType<boolean>,
		isLoading: Boolean as PropType<boolean>,
		isSucceeded: Boolean as PropType<boolean>,
		sponsorTokenRequired: Boolean as PropType<boolean>,
		currency: String as PropType<CURRENCY>,
		usage: String as PropType<string>,
	},
	emits: ["save", "remove", "test", "disable"],
	computed: {
		saveButtonLabel(): string {
			const { isError, isUnknown, isRunning } = this.testState;
			if (isRunning) return this.$t("config.validation.running");
			if (this.isSaving) return this.$t("config.general.saving");
			if (isError) return this.$t("config.general.forceSave");
			if (isUnknown) return this.$t("config.general.validateSave");
			return this.$t("config.general.save");
		},
		buttonClass(): string {
			if (this.isSucceeded) return "btn btn-succeeded";
			if (this.testState.isError) return "btn btn-danger";
			return "btn btn-primary";
		},
	},
	methods: {
		handleSave(): void {
			const force = this.testState.isError;
			this.$emit("save", force);
		},
	},
});
</script>
