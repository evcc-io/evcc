<!-- oxlint-disable vue/no-v-html -->
<template>
	<div class="form-row">
		<label :for="id">
			<div class="form-label">
				{{ label }}
				<small v-if="deprecated" class="evcc-gray">{{
					$t("config.form.deprecated")
				}}</small>
				<small v-else-if="optional && !readonly" class="evcc-gray">{{
					$t("config.form.optional")
				}}</small>
			</div>
		</label>
		<div class="w-100">
			<slot />
		</div>
		<div v-if="error" class="invalid-feedback d-block">{{ error }}</div>
		<div v-if="warning" class="form-text text-warning mt-1" role="status">
			{{ warning }}
		</div>
		<div class="form-text evcc-gray">
			<div v-if="deviceValue" class="hyphenate">
				{{ $t("config.form.deviceValue") }}: {{ deviceValue }} ({{
					$t("config.form.deviceValueHint")
				}})
			</div>
			<div v-else-if="example" class="hyphenate">
				{{ $t("config.form.example") }}: {{ example }}
			</div>
			<div v-if="help">
				<Markdown :markdown="help" class="text-gray hyphenate" />
				<a v-if="link" class="text-gray" :href="link" target="_blank">
					{{ $t("config.general.docsLink") }}
				</a>
			</div>
			<slot name="footer" />
			<div v-if="danger" class="alert alert-danger my-2" role="alert">
				<strong>{{ $t("config.form.danger") }}:</strong> {{ danger }}
			</div>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import { docsPrefix } from "@/i18n";
import Markdown from "./Markdown.vue";

export default defineComponent({
	name: "FormRow",
	components: { Markdown },
	props: {
		id: String,
		label: String,
		help: String,
		optional: Boolean,
		deprecated: Boolean,
		readonly: Boolean,
		error: String,
		warning: String,
		danger: String,
		example: String,
		deviceValue: String,
		docsLink: String,
	},
	computed: {
		link() {
			return this.docsLink ? `${docsPrefix()}${this.docsLink}` : null;
		},
	},
});
</script>
<style scoped>
.form-row {
	margin-bottom: 1.5rem;
}
</style>
