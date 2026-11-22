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
				<div
					class="alert py-2 d-flex align-items-center gap-2"
					:class="`alert-${healthVariant}`"
					role="status"
					data-testid="backup-health"
				>
					<span
						v-if="health === 'running'"
						class="spinner-border spinner-border-sm"
						aria-hidden="true"
					></span>
					{{ $t(`config.backup.health.${health}`) }}
				</div>
				<dl class="row mb-0">
					<dt class="col-sm-4">{{ $t("config.backup.status.lastSuccess") }}</dt>
					<dd class="col-sm-8" data-testid="backup-last-success">
						<template v-if="status.lastSuccess">
							<span :class="{ 'text-warning': health === 'overdue' }">
								{{ fmtFullDateTime(new Date(status.lastSuccess)) }}
								({{ fmtTimeAgo(new Date(status.lastSuccess).getTime() - now) }})
							</span>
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
						<dt class="col-sm-4">
							{{
								status.retry
									? $t("config.backup.status.retry")
									: $t("config.backup.status.next")
							}}
						</dt>
						<dd class="col-sm-8" data-testid="backup-next">
							{{ fmtFullDateTime(new Date(status.next)) }}
							({{ fmtTimeAgo(new Date(status.next).getTime() - now) }})
						</dd>
					</template>
					<template v-if="!filesInvalid">
						<dt class="col-sm-4">{{ $t("config.backup.status.stored") }}</dt>
						<dd class="col-sm-8" data-testid="backup-stored">
							<span
								v-if="filesLoading"
								class="spinner-border spinner-border-sm"
								role="status"
								aria-hidden="true"
							></span>
							<span v-else-if="filesError" class="text-danger">
								{{ $t("config.backup.status.storedUnknown") }}
							</span>
							<template v-else-if="filesCount !== null">
								{{
									$t("config.backup.status.storedCount", {
										count: filesCount,
										keep: savedConfig?.keep,
									})
								}}
								<span
									v-if="savedConfig?.keep && filesCount > savedConfig.keep"
									class="d-block text-warning"
									data-testid="backup-stored-excess"
								>
									{{ $t("config.backup.status.storedExcess") }}
								</span>
							</template>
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

				<p class="evcc-gray mb-4" data-testid="backup-retry-hint">
					{{ $t("config.backup.schedule.retryHint") }}
				</p>
			</template>
		</template>
	</JsonModal>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import JsonModal from "./JsonModal.vue";
import FormRow from "./FormRow.vue";
import formatter from "@/mixins/formatter";
import api from "@/api";
import store from "@/store";
import type { BackupConfig, BackupStatus } from "@/types/evcc";
import { backupHealth, type BackupHealth } from "./backupHealth";
import { backupError, type BackupError } from "./backupErrors";

export default defineComponent({
	name: "BackupModal",
	components: { FormRow, JsonModal },
	mixins: [formatter],
	emits: ["changed"],
	data() {
		return {
			testing: false,
			testResult: null as ({ ok: boolean } & BackupError) | null,
			runDetail: "" as string | undefined,
			running: false,
			runMessage: "",
			runFailed: false,
			filesCount: null as number | null,
			filesLoading: false,
			filesError: false,
			// invalid settings, the folder cannot be listed at all
			filesInvalid: false,
			now: Date.now(),
		};
	},
	computed: {
		configured(): boolean {
			return !!store.state.backup?.config?.path;
		},
		fromYaml(): boolean {
			return store.state.backup?.yamlSource === "file";
		},
		status(): BackupStatus {
			return store.state.backup?.status || { running: false };
		},
		lastError(): BackupError {
			return backupError(this.$t, this.status.lastError, this.status.lastErrorCode);
		},
		savedConfig(): BackupConfig | undefined {
			return store.state.backup?.config;
		},
		health(): BackupHealth {
			return backupHealth(this.savedConfig, this.status, this.now);
		},
		healthVariant(): string {
			switch (this.health) {
				case "ok":
					return "success";
				case "failed":
					return "danger";
				case "overdue":
					return "warning";
				default:
					return "secondary";
			}
		},
		runDisabled(): boolean {
			// the service only runs after a restart with a saved configuration
			return !this.status.next && !this.status.lastSuccess && !this.status.lastError;
		},
		runMessageClass(): string {
			return this.runFailed ? "text-danger" : "text-success";
		},
		weekdays(): { value: number; name: string }[] {
			const fmt = new Intl.DateTimeFormat(this.$i18n?.locale, { weekday: "long" });
			// 2026-11-16 is a Monday, list Monday first
			return [1, 2, 3, 4, 5, 6, 0].map((value) => ({
				value,
				name: fmt.format(new Date(2026, 10, 15 + value)),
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
			this.resetMessages();
			if (this.configured) this.loadFiles();
		},
		async loadFiles() {
			this.filesLoading = true;
			this.filesError = false;
			this.filesInvalid = false;
			try {
				const res = await api.get("/config/backup/files", {
					validateStatus: (code: number) => code === 200 || code === 400,
				});
				if (res.status === 400) {
					this.filesInvalid = true;
					this.filesCount = null;
				} else {
					this.filesCount = res.data?.length ?? 0;
				}
			} catch {
				this.filesError = true;
				this.filesCount = null;
			}
			this.filesLoading = false;
		},
		resetMessages() {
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
				if (res.status === 200) this.loadFiles();
				if (res.status === 200) {
					this.runMessage = this.$t("config.backup.runSuccess", { file: res.data });
					this.runDetail = "";
				} else if (res.status === 500) {
					// the failed backup is shown as last error in the status
					this.runMessage = "";
					this.runDetail = "";
				} else if (res.data?.error === "configuration changed, restart required") {
					this.runMessage = this.$t("config.backup.runRestartRequired");
					this.runDetail = "";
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
