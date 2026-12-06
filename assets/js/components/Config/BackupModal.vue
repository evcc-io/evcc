<template>
	<JsonModal
		name="backup"
		:title="$t('config.backup.title')"
		:description="$t('config.backup.description')"
		endpoint="/config/backup"
		state-key="backup.config"
		:transform-read-values="withDefaults"
		:disable-remove="!configured || fromYaml"
		:disable-save="fromYaml"
		@open="onOpen"
		@changed="$emit('changed')"
	>
		<template #default="{ values, changes }">
			<div v-if="fromYaml" class="alert alert-info" data-testid="backup-yaml">
				{{ $t("config.backup.yamlHint") }}
			</div>

			<div v-if="configured" class="mb-4" data-testid="backup-status">
				<h6>{{ $t("config.backup.status.title") }}</h6>
				<dl class="row mb-0">
					<dt class="col-sm-4">{{ $t("config.backup.status.lastSuccess") }}</dt>
					<dd class="col-sm-8" data-testid="backup-last-success">
						<template v-if="status.running">
							{{ $t("config.backup.status.running") }}
						</template>
						<template v-else-if="status.lastSuccess">
							{{ fmtFullDateTime(new Date(status.lastSuccess)) }}
							({{ fmtTimeAgo(new Date(status.lastSuccess).getTime() - now) }})
							<span class="d-block text-muted text-break">{{ status.lastFile }}</span>
						</template>
						<template v-else>{{ $t("config.backup.status.never") }}</template>
					</dd>
					<template v-if="status.lastError">
						<dt class="col-sm-4 text-danger">
							{{ $t("config.backup.status.lastError") }}
						</dt>
						<dd class="col-sm-8 text-danger" data-testid="backup-last-error">
							{{ fmtFullDateTime(new Date(status.lastErrorTime!)) }}
							<span class="d-block text-break">{{ lastError.message }}</span>
							<span v-if="lastError.detail" class="d-block evcc-gray text-break">
								{{ lastError.detail }}
							</span>
						</dd>
					</template>
					<template v-if="status.next">
						<dt class="col-sm-4">{{ $t("config.backup.status.next") }}</dt>
						<dd class="col-sm-8" data-testid="backup-next">
							{{ fmtFullDateTime(new Date(status.next)) }}
							({{ fmtTimeAgo(new Date(status.next).getTime() - now) }})
						</dd>
					</template>
				</dl>
				<button
					type="button"
					class="btn btn-outline-primary btn-sm mt-2"
					:disabled="running || changes || runDisabled"
					data-testid="backup-run"
					@click="runBackup"
				>
					<span
						v-if="running"
						class="spinner-border spinner-border-sm"
						role="status"
						aria-hidden="true"
					></span>
					{{ $t("config.backup.runNow") }}
				</button>
				<p v-if="runMessage" class="mt-2 mb-0" :class="runMessageClass">
					{{ runMessage }}
					<span v-if="runDetail" class="d-block evcc-gray text-break">
						{{ runDetail }}
					</span>
				</p>
			</div>

			<!-- values are empty while the modal opens -->
			<template v-if="values?.schedule">
				<h6>{{ $t("config.backup.folder.title") }}</h6>
				<FormRow
					id="backupPath"
					:label="$t('config.backup.folder.path')"
					:help="$t('config.backup.folder.pathHelp')"
					example="/media/usb/evcc-backup"
				>
					<input
						id="backupPath"
						v-model="values.path"
						class="form-control"
						:disabled="fromYaml"
						required
					/>
				</FormRow>

				<div class="mb-4">
					<button
						type="button"
						class="btn btn-outline-secondary btn-sm"
						:disabled="testing"
						data-testid="backup-test"
						@click="testFolder(values)"
					>
						<span
							v-if="testing"
							class="spinner-border spinner-border-sm"
							role="status"
							aria-hidden="true"
						></span>
						{{ $t("config.backup.folder.test") }}
					</button>
					<div
						v-if="testResult"
						class="mt-2"
						:class="testResult.ok ? 'text-success' : 'text-danger'"
						data-testid="backup-test-result"
					>
						{{ testResult.message }}
						<span v-if="testResult.detail" class="d-block evcc-gray text-break">
							{{ testResult.detail }}
						</span>
					</div>
				</div>

				<h6>{{ $t("config.backup.schedule.title") }}</h6>
				<FormRow id="backupSchedule" :label="$t('config.backup.schedule.frequency')">
					<select
						id="backupSchedule"
						v-model="values.schedule"
						class="form-select"
						:disabled="fromYaml"
					>
						<option value="daily">{{ $t("config.backup.schedule.daily") }}</option>
						<option value="weekly">{{ $t("config.backup.schedule.weekly") }}</option>
					</select>
				</FormRow>
				<FormRow
					v-if="values.schedule === 'weekly'"
					id="backupWeekday"
					:label="$t('config.backup.schedule.weekday')"
				>
					<select
						id="backupWeekday"
						v-model.number="values.weekday"
						class="form-select"
						:disabled="fromYaml"
					>
						<option v-for="d in weekdays" :key="d.value" :value="d.value">
							{{ d.name }}
						</option>
					</select>
				</FormRow>
				<FormRow id="backupTime" :label="$t('config.backup.schedule.time')">
					<input
						id="backupTime"
						v-model="values.time"
						type="time"
						class="form-control w-auto"
						:disabled="fromYaml"
						required
					/>
				</FormRow>
				<FormRow
					id="backupKeep"
					:label="$t('config.backup.schedule.keep')"
					:help="$t('config.backup.schedule.keepHelp')"
				>
					<input
						id="backupKeep"
						v-model.number="values.keep"
						type="number"
						min="1"
						max="365"
						class="form-control w-auto"
						:disabled="fromYaml"
						required
					/>
				</FormRow>
			</template>
		</template>
	</JsonModal>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import JsonModal from "./JsonModal.vue";
import FormRow from "./FormRow.vue";
import formatter from "@/mixins/formatter";
import api from "@/api";
import type { Backup, BackupConfig, BackupStatus } from "@/types/evcc";
import { backupError, type BackupError } from "./backupErrors";

export default defineComponent({
	name: "BackupModal",
	components: { FormRow, JsonModal },
	mixins: [formatter],
	props: {
		/** Saved configuration and status of the automatic backup. */
		backup: { type: Object as PropType<Backup>, default: undefined },
	},
	emits: ["changed"],
	data() {
		return {
			testing: false,
			testResult: null as ({ ok: boolean } & BackupError) | null,
			runDetail: "" as string | undefined,
			running: false,
			runMessage: "",
			runFailed: false,
			now: Date.now(),
		};
	},
	computed: {
		configured(): boolean {
			return !!this.backup?.config?.path;
		},
		fromYaml(): boolean {
			return this.backup?.yamlSource === "file";
		},
		status(): BackupStatus {
			return this.backup?.status || { running: false };
		},
		lastError(): BackupError {
			return backupError(this.$t, this.status.lastError, this.status.lastErrorCode);
		},
		runDisabled(): boolean {
			// the service only runs after a restart with a saved configuration
			return !this.status.next && !this.status.lastSuccess && !this.status.lastError;
		},
		runMessageClass(): string {
			return this.runFailed ? "text-danger" : "text-success";
		},
		weekdays(): { value: number; name: string }[] {
			// list Monday first
			return [1, 2, 3, 4, 5, 6, 0].map((value) => ({
				value,
				name: this.fmtWeekdayByIndex(value, "long"),
			}));
		},
	},
	methods: {
		withDefaults(config?: BackupConfig): BackupConfig {
			return {
				schedule: config?.schedule || "daily",
				time: config?.time || "03:00",
				weekday: config?.weekday ?? 0,
				keep: config?.keep || 7,
				path: config?.path || "",
			};
		},
		onOpen() {
			this.now = Date.now();
			this.testResult = null;
			this.runMessage = "";
			this.runDetail = "";
			this.runFailed = false;
		},
		async testFolder(values: BackupConfig) {
			this.testing = true;
			this.testResult = null;
			try {
				const res = await api.post("/config/backup/test", values, {
					validateStatus: (code: number) => [200, 400].includes(code),
				});
				this.testResult =
					res.status === 200
						? { ok: true, message: this.$t("config.backup.folder.testSuccess") }
						: { ok: false, ...backupError(this.$t, res.data?.error, res.data?.code) };
			} catch (e) {
				this.testResult = { ok: false, message: (e as Error).message };
			}
			this.testing = false;
		},
		async runBackup() {
			this.running = true;
			this.runMessage = "";
			this.runDetail = "";
			try {
				const res = await api.post("/config/backup/run", null, {
					validateStatus: (code: number) => [200, 400, 409, 500].includes(code),
				});
				this.runFailed = res.status !== 200;
				this.now = Date.now();
				if (res.status === 200) {
					this.runMessage = this.$t("config.backup.runSuccess", { file: res.data });
				} else if (res.status === 500) {
					// the failed backup is shown as last error in the status
				} else if (res.data?.code === "restartRequired") {
					this.runMessage = this.$t("config.backup.runRestartRequired");
				} else {
					const err = backupError(this.$t, res.data?.error, res.data?.code);
					this.runMessage = err.message;
					this.runDetail = err.detail;
				}
			} catch (e) {
				this.runFailed = true;
				this.runMessage = (e as Error).message;
			}
			this.running = false;
		},
	},
});
</script>
