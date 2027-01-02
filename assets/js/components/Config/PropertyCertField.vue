<template>
	<div>
		<textarea :id="id" v-model="value" class="form-control" rows="3" :required="required" />
		<div class="d-flex justify-content-end">
			<button
				type="button"
				class="btn btn-link btn-sm text-muted pe-0"
				@click="openFilePicker"
			>
				{{ $t("config.general.readFromFile") }}
			</button>
			<input
				ref="fileInput"
				type="file"
				class="d-none"
				accept=".crt,.pem,.cer,.csr,.key"
				@change="readFile"
			/>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
export default defineComponent({
	name: "PropertyCertField",
	props: {
		id: String,
		modelValue: String,
		required: Boolean,
	},
	emits: ["update:modelValue"],
	computed: {
		value: {
			get() {
				return this.modelValue;
			},
			set(value: string | undefined) {
				this.$emit("update:modelValue", value);
			},
		},
	},
	methods: {
		openFilePicker() {
			(this.$refs["fileInput"] as HTMLInputElement).click();
		},
		readFile(event: Event) {
			const file = (event.target as HTMLInputElement).files?.[0];
			if (!file) return;
			const reader = new FileReader();
			reader.onload = () => {
				if (typeof reader.result === "string") this.value = reader.result;
			};
			reader.readAsText(file);
		},
	},
});
</script>
