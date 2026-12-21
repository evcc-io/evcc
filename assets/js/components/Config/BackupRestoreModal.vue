<template>
	<div>
		<GenericModal
			id="backupRestoreModal"
			config-modal-name="backuprestore"
			:title="$t('config.system.backupRestore.title')"
			data-testid="backup-restore-modal"
			@closed="backupRestoreModalClosed"
		>
			<p>
				<span>{{ $t("config.system.backupRestore.description") }}</span>
			</p>

			<div class="mb-3">
				<h6>
					{{ $t("config.system.backupRestore.backup.title") }}
				</h6>

				<p>
					{{ $t("config.system.backupRestore.backup.description") }}
				</p>
				<button
					data-testid="backup-restore-open-confirm-modal"
					class="btn btn-outline-secondary"
					@click="openBackupRestoreConfirmModal('backup')"
				>
					{{ $t("config.system.backupRestore.backup.action") }}
				</button>
			</div>
			<div class="mb-3">
				<h6>
					{{ $t("config.system.backupRestore.restore.title") }}
				</h6>
				<p>
					{{ $t("config.system.backupRestore.restore.description") }}
				</p>

				<form @submit.prevent="openBackupRestoreConfirmModal('restore')">
					<FormRow
						id="restoreFile"
						:label="$t('config.system.backupRestore.restore.labelFile')"
					>
						<PropertyFileField
							id="restoreFile"
							ref="fileInput"
							:accepted="['.db', '.gz', '.age']"
							required
							@file-changed="fileChanged"
						/>
					</FormRow>

					<button class="btn btn-outline-danger mt-2" :disabled="file === null">
						{{ $t("config.system.backupRestore.restore.action") }}
					</button>
				</form>
			</div>
			<section class="mb-3" :aria-label="$t('config.backup.title')">
				<h6>{{ $t("config.backup.title") }}</h6>
				<p>{{ $t("config.backup.description") }}</p>

				<div v-if="fromYaml" class="alert alert-info">
					{{ $t("config.backup.yamlHint") }}
				</div>

				<dl v-if="autoConfigured && !editing" class="row mb-0">
					<dt class="col-sm-4">{{ $t("config.backup.folder.path") }}</dt>
					<dd class="col-sm-8 text-break">{{ autoConfig?.path }}</dd>
					<dt class="col-sm-4">{{ $t("config.backup.status.lastSuccess") }}</dt>
					<dd class="col-sm-8">
						<template v-if="autoStatus.running">
							{{ $t("config.backup.status.running") }}
						</template>
						<template v-else-if="autoStatus.lastSuccess">
							{{ fmtFullDateTime(new Date(autoStatus.lastSuccess)) }}
							({{ fmtTimeAgo(new Date(autoStatus.lastSuccess).getTime() - now) }})
							<span class="d-block text-muted text-break">
								{{ autoStatus.lastFile }}
							</span>
						</template>
						<template v-else>{{ $t("config.backup.status.never") }}</template>
					</dd>
					<template v-if="autoStatus.lastError">
						<dt class="col-sm-4 text-danger">
							{{ $t("config.backup.status.lastError") }}
						</dt>
						<dd class="col-sm-8 text-danger">
							{{ fmtFullDateTime(new Date(autoStatus.lastErrorTime!)) }}
							<span class="d-block text-break">{{ lastError.message }}</span>
							<span v-if="lastError.detail" class="d-block evcc-gray text-break">
								{{ lastError.detail }}
							</span>
						</dd>
					</template>
					<template v-if="autoStatus.next">
						<dt class="col-sm-4">{{ $t("config.backup.status.next") }}</dt>
						<dd class="col-sm-8">
							{{ fmtFullDateTime(new Date(autoStatus.next)) }}
							({{ fmtTimeAgo(new Date(autoStatus.next).getTime() - now) }})
						</dd>
					</template>
				</dl>

				<p v-if="runMessage && !editing" role="status" :class="runMessageClass">
					{{ runMessage }}
					<span v-if="runDetail" class="d-block evcc-gray text-break">
						{{ runDetail }}
					</span>
				</p>

				<div v-if="!editing" class="d-flex gap-2 flex-wrap">
					<button
						v-if="autoConfigured"
						type="button"
						class="btn btn-outline-primary"
						:disabled="autoStatus.running || !autoStatus.next"
						@click="openBackupRestoreConfirmModal('autoRun')"
					>
						{{ $t("config.backup.runNow") }}
					</button>
					<button
						v-if="!fromYaml"
						type="button"
						class="btn btn-outline-secondary"
						@click="startEditing"
					>
						{{ autoConfigured ? $t("config.backup.edit") : $t("config.backup.setup") }}
					</button>
				</div>

				<form v-else @submit.prevent="openBackupRestoreConfirmModal('autoSave')">
					<FormRow
						id="backupPath"
						:label="$t('config.backup.folder.path')"
						:help="$t('config.backup.folder.pathHelp')"
						example="/media/usb/evcc-backup"
					>
						<input
							id="backupPath"
							v-model="autoForm.path"
							class="form-control"
							required
						/>
					</FormRow>
					<FormRow id="backupSchedule" :label="$t('config.backup.schedule.frequency')">
						<select id="backupSchedule" v-model="autoForm.schedule" class="form-select">
							<option value="daily">{{ $t("config.backup.schedule.daily") }}</option>
							<option value="weekly">
								{{ $t("config.backup.schedule.weekly") }}
							</option>
						</select>
					</FormRow>
					<FormRow
						v-if="autoForm.schedule === 'weekly'"
						id="backupWeekday"
						:label="$t('config.backup.schedule.weekday')"
					>
						<select
							id="backupWeekday"
							v-model.number="autoForm.weekday"
							class="form-select"
						>
							<option v-for="d in weekdays" :key="d.value" :value="d.value">
								{{ d.name }}
							</option>
						</select>
					</FormRow>
					<FormRow id="backupTime" :label="$t('config.backup.schedule.time')">
						<input
							id="backupTime"
							v-model="autoForm.time"
							type="time"
							class="form-control w-auto"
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
							v-model.number="autoForm.keep"
							type="number"
							min="1"
							max="365"
							class="form-control w-auto"
							required
						/>
					</FormRow>
					<div class="d-flex gap-2 flex-wrap">
						<button
							type="button"
							class="btn btn-outline-secondary"
							@click="editing = false"
						>
							{{ $t("config.system.backupRestore.cancel") }}
						</button>
						<button
							v-if="autoConfigured"
							type="button"
							class="btn btn-outline-danger"
							@click="openBackupRestoreConfirmModal('autoRemove')"
						>
							{{ $t("config.backup.remove") }}
						</button>
						<button type="submit" class="btn btn-primary">
							{{ $t("config.backup.save") }}
						</button>
					</div>
				</form>
			</section>

			<div class="mb-3">
				<h6>
					{{ $t("config.system.backupRestore.reset.title") }}
				</h6>
				<p>{{ $t("config.system.backupRestore.reset.description") }}</p>

				<form @submit.prevent="openBackupRestoreConfirmModal('reset')">
					<div class="d-flex flex-column mb-2">
						<div class="d-flex mb-1">
							<input
								id="resetSessions"
								v-model="selectedReset.sessions"
								class="form-check-input"
								type="checkbox"
							/>
							<label class="form-check-label ms-2" for="resetSessions">
								<span>{{ $t("config.system.backupRestore.reset.sessions") }}</span>
								<br />
								<small>
									{{
										$t("config.system.backupRestore.reset.sessionsDescription")
									}}
								</small>
							</label>
						</div>

						<div class="d-flex mb-1">
							<input
								id="resetSettings"
								v-model="selectedReset.settings"
								class="form-check-input"
								type="checkbox"
							/>
							<label class="form-check-label ms-2" for="resetSettings">
								<span>{{ $t("config.system.backupRestore.reset.settings") }}</span>
								<br />
								<small>
									{{
										$t("config.system.backupRestore.reset.settingsDescription")
									}}
								</small>
							</label>
						</div>

						<div class="d-flex mb-1">
							<input
								id="resetRemote"
								v-model="selectedReset.remote"
								class="form-check-input"
								type="checkbox"
							/>
							<label class="form-check-label ms-2" for="resetRemote">
								<span>{{ $t("config.system.backupRestore.reset.remote") }}</span>
								<br />
								<small>
									{{ $t("config.system.backupRestore.reset.remoteDescription") }}
								</small>
							</label>
						</div>
					</div>

					<button
						class="btn btn-outline-danger mt-3"
						:disabled="
							!selectedReset.sessions &&
							!selectedReset.settings &&
							!selectedReset.remote
						"
					>
						{{ $t("config.system.backupRestore.reset.action") }}
					</button>
				</form>
			</div>
			<p>
				<small>
					{{ $t("config.system.backupRestore.note") }}
				</small>
			</p>
		</GenericModal>
		<GenericModal
			id="backupRestoreConfirmModal"
			:title="$t(`config.system.backupRestore.${confirmType}.title`)"
			size="md"
			data-testid="backup-restore-confirm-modal"
			@close="confirmModalClose"
			@closed="confirmType = ''"
		>
			<form @submit.prevent="submit">
				<p>
					<span>{{
						$t(`config.system.backupRestore.${confirmType}.confirmationText`)
					}}</span>
				</p>

				<div v-if="actionError" class="alert alert-danger" role="alert">
					{{ actionError.message }}
					<span v-if="actionError.detail" class="d-block text-break">
						{{ actionError.detail }}
					</span>
				</div>

				<div v-if="confirmType === 'backup'" class="d-flex mb-3">
					<input
						id="backupEncrypt"
						v-model="encrypt"
						class="form-check-input"
						type="checkbox"
					/>
					<label class="form-check-label ms-2" for="backupEncrypt">
						<span>{{ $t("config.system.backupRestore.backup.encrypt") }}</span>
						<br />
						<small>{{ encryptDescription }}</small>
					</label>
				</div>

				<PasswordInput
					v-if="!authDisabled"
					v-model:password="password"
					:error="error"
					:iframe-hint="iframeHint"
				/>

				<FormRow
					v-if="showBackupPassword"
					id="backupPassword"
					:label="$t('config.system.backupRestore.backupPassword')"
					:help="backupPasswordHelp"
					:error="backupPasswordError"
				>
					<input
						id="backupPassword"
						v-model="backupPassword"
						type="password"
						class="form-control"
						autocomplete="off"
						required
					/>
				</FormRow>
				<FormRow
					v-if="showBackupPasswordRepeat"
					id="backupPasswordRepeat"
					:label="$t('config.system.backupRestore.backupPasswordRepeat')"
				>
					<input
						id="backupPasswordRepeat"
						v-model="backupPasswordRepeat"
						type="password"
						class="form-control"
						autocomplete="off"
						required
					/>
				</FormRow>

				<div class="d-flex justify-content-between gap-2 flex-wrap">
					<button
						:disabled="loading"
						type="button"
						class="btn btn-outline-secondary"
						data-bs-dismiss="modal"
					>
						<span>{{ $t(`config.system.backupRestore.cancel`) }}</span>
					</button>

					<button
						data-testid="backup-restore-download"
						type="submit"
						class="btn text-truncate"
						:class="dangerous ? 'btn-danger' : 'btn-primary'"
						:disabled="loading"
					>
						<span
							v-if="loading"
							class="spinner-border spinner-border-sm"
							role="status"
							aria-hidden="true"
						></span>
						{{ $t(`config.system.backupRestore.${confirmType}.confirmationButton`) }}
					</button>
				</div>
			</form>
		</GenericModal>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import GenericModal from "../Helper/GenericModal.vue";
import api, { downloadFile } from "@/api";
import { dispatchDownload } from "@/utils/native";
import PropertyFileField from "./PropertyFileField.vue";
import FormRow from "./FormRow.vue";
import { isLoggedIn } from "../Auth/auth";
import type { AxiosResponse } from "axios";
import Modal from "bootstrap/js/dist/modal";
import PasswordInput from "../Auth/PasswordInput.vue";
import restart, { showRestarting } from "@/restart";
import formatter from "@/mixins/formatter";
import type { Backup, BackupConfig, BackupStatus } from "@/types/evcc";
import { backupError, type BackupError } from "./backupErrors";

type ConfirmType = "backup" | "restore" | "reset" | "autoSave" | "autoRemove" | "autoRun" | "";

const validateStatus = (code: number) => [200, 204, 401, 403, 422].includes(code);
const withErrors = (code: number) => validateStatus(code) || [400, 409, 500].includes(code);

const ENCRYPTED_MAGIC = "age-encryption.org/v1";

export default defineComponent({
	name: "BackupRestoreModal",
	components: { GenericModal, PropertyFileField, FormRow, PasswordInput },
	mixins: [formatter],
	props: {
		authDisabled: Boolean,
		wizardPending: Boolean,
		/** Configuration and status of the automatic backup. */
		backup: { type: Object as PropType<Backup>, default: undefined },
	},
	data() {
		return {
			selectedReset: {
				sessions: false,
				settings: false,
				remote: false,
			},
			file: null as File | null,
			fileEncrypted: false,
			encrypt: true,
			backupPassword: "",
			backupPasswordRepeat: "",
			backupPasswordError: "",
			backupPasswordRequired: false,
			confirmType: "" as ConfirmType,
			password: "",
			loading: false,
			iframeHint: false,
			error: "",
			actionError: null as BackupError | null,
			hideBackupRestoreModal: false,
			editing: false,
			autoForm: {} as BackupConfig,
			runMessage: "",
			runDetail: "" as string | undefined,
			runFailed: false,
			now: Date.now(),
		};
	},
	computed: {
		autoConfig(): BackupConfig | undefined {
			return this.backup?.config;
		},
		autoConfigured(): boolean {
			return !!this.autoConfig?.path;
		},
		autoStatus(): BackupStatus {
			return this.backup?.status || { running: false };
		},
		fromYaml(): boolean {
			return this.backup?.yamlSource === "file";
		},
		lastError(): BackupError {
			return backupError(this.$t, this.autoStatus.lastError, this.autoStatus.lastErrorCode);
		},
		runMessageClass(): string {
			return this.runFailed ? "text-danger" : "text-success";
		},
		dangerous(): boolean {
			return ["restore", "reset", "autoRemove"].includes(this.confirmType);
		},
		weekdays(): { value: number; name: string }[] {
			// list Monday first
			return [1, 2, 3, 4, 5, 6, 0].map((value) => ({
				value,
				name: this.fmtWeekdayByIndex(value, "long"),
			}));
		},
		restarting() {
			return restart.restarting;
		},
		showBackupPassword() {
			if (this.confirmType === "backup") {
				return this.encrypt && this.authDisabled;
			}
			if (this.confirmType === "restore") {
				return this.backupPasswordRequired || (this.fileEncrypted && this.authDisabled);
			}
			return false;
		},
		showBackupPasswordRepeat() {
			return this.showBackupPassword && this.confirmType === "backup";
		},
		backupPasswordHelp() {
			return this.confirmType === "restore"
				? this.$t("config.system.backupRestore.restore.backupPasswordHelp")
				: undefined;
		},
		encryptDescription() {
			if (!this.encrypt) {
				return this.$t("config.system.backupRestore.backup.encryptDisabled");
			}
			return this.authDisabled
				? this.$t("config.system.backupRestore.backup.encryptBackupPassword")
				: this.$t("config.system.backupRestore.backup.encryptAdminPassword");
		},
		// the admin password protects the backup unless a dedicated one is entered
		effectiveBackupPassword() {
			return this.showBackupPassword ? this.backupPassword : this.password;
		},
	},
	watch: {
		restarting(newVal) {
			// wait for restarte before navigate (ensure lazy chunks are available)
			if (!newVal && restart.navigateHomeAfterRestart) {
				// home would redirect back to the already open wizard
				if (!this.wizardPending) this.$router.push({ path: "/" });
				restart.navigateHomeAfterRestart = false;
			}
		},
	},
	methods: {
		resetBackupRestoreConfirmModal() {
			this.password = "";
			this.encrypt = true;
			this.backupPassword = "";
			this.backupPasswordRepeat = "";
			this.backupPasswordError = "";
			this.backupPasswordRequired = false;
			this.loading = false;
			this.iframeHint = false;
			this.error = "";
			this.actionError = null;
		},
		resetBackupRestoreModal() {
			this.selectedReset = {
				sessions: false,
				settings: false,
				remote: false,
			};
			this.file = null;
			this.fileEncrypted = false;
			restart.navigateHomeAfterRestart = false;
			this.hideBackupRestoreModal = false;
			this.editing = false;
			this.runMessage = "";
			this.runDetail = "";
			this.runFailed = false;
			(
				this.$refs["fileInput"] as InstanceType<typeof PropertyFileField> | undefined
			)?.reset();
		},
		reset() {
			this.resetBackupRestoreConfirmModal();
			this.resetBackupRestoreModal();
			this.backupRestoreConfirmModal().hide();
			this.backupRestoreModal().hide();
		},
		backupRestoreModal() {
			return Modal.getOrCreateInstance(
				document.getElementById("backupRestoreModal") as HTMLElement
			);
		},
		backupRestoreConfirmModal() {
			return Modal.getOrCreateInstance(
				document.getElementById("backupRestoreConfirmModal") as HTMLElement
			);
		},
		startEditing() {
			// defaults for a new configuration, the backend requires all fields
			const c = this.autoConfig;
			this.autoForm = {
				schedule: c?.schedule || "daily",
				time: c?.time || "03:00",
				weekday: c?.weekday ?? 1,
				keep: c?.keep || 7,
				path: c?.path || "",
			};
			this.runMessage = "";
			this.editing = true;
		},
		openBackupRestoreConfirmModal(type: ConfirmType) {
			this.resetBackupRestoreConfirmModal();
			this.backupRestoreConfirmModal().show();
			this.backupRestoreModal().hide();
			this.confirmType = type;
		},
		closeModal() {
			this.backupRestoreModal().hide();
		},
		showModal() {
			this.now = Date.now();
			this.backupRestoreModal().show();
		},
		closeConfirmModal() {
			this.backupRestoreConfirmModal().hide();
		},
		async fileChanged(file: File) {
			this.file = file;
			this.fileEncrypted = false;
			const head = await file.slice(0, ENCRYPTED_MAGIC.length).text();
			if (this.file === file) {
				this.fileEncrypted = head === ENCRYPTED_MAGIC;
			}
		},
		/** Runs the action, responses with an accepted status are returned to the caller. */
		async call(
			action: Promise<AxiosResponse>,
			accepted: number[] = []
		): Promise<AxiosResponse | null> {
			let r = null;
			this.loading = true;
			this.error = "";
			this.backupPasswordError = "";
			this.actionError = null;

			try {
				const res = await action;

				if (res.status === 200 || res.status === 204) {
					if (!isLoggedIn()) {
						this.iframeHint = true;
					} else {
						r = res;
					}
				} else if (res.status === 401) {
					this.error = this.$t("loginModal.invalid");
				} else if (res.status === 422) {
					if (this.showBackupPassword) {
						this.backupPasswordError = this.$t(
							"config.system.backupRestore.restore.backupPasswordInvalid"
						);
					}
					this.backupPasswordRequired = true;
				} else if (accepted.includes(res.status)) {
					r = res;
				} else if (res.status === 400) {
					this.actionError =
						res.data?.code === "invalidBackup"
							? {
									message: this.$t(
										"config.system.backupRestore.restore.errorInvalidFile"
									),
								}
							: backupError(
									this.$t,
									res.data?.error || res.statusText,
									res.data?.code
								);
				}
			} catch (err) {
				// the error object holds the password headers
				console.error(String(err));
				if (err instanceof Error) {
					this.error = err.message;
				}
			} finally {
				this.loading = false;
			}
			return r;
		},
		async downloadBackup() {
			if (this.showBackupPassword) {
				// header values are trimmed in transit
				if (this.backupPassword !== this.backupPassword.trim()) {
					this.backupPasswordError = this.$t(
						"config.system.backupRestore.backupPasswordSpaces"
					);
					return;
				}
				if (this.backupPassword !== this.backupPasswordRepeat) {
					this.backupPasswordError = this.$t("passwordModal.noMatch");
					return;
				}
			}
			const headers: Record<string, string> = { "X-Admin-Password": this.password };
			if (this.encrypt) {
				headers["X-Backup-Password"] = this.effectiveBackupPassword;
			}
			if (dispatchDownload("/api/db/backup", headers)) {
				this.closeConfirmModal();
				return;
			}
			const res = await this.call(
				api.get("/db/backup", {
					headers,
					responseType: "blob",
					validateStatus,
				})
			);
			if (res) {
				this.closeConfirmModal();
				downloadFile(res);
			}
		},
		async restoreDatabase() {
			// the backup password is ignored for unencrypted files
			const headers = {
				"X-Admin-Password": this.password,
				"X-Backup-Password": this.effectiveBackupPassword,
			};
			const formData = new FormData();
			formData.append("file", this.file!);

			const res = await this.call(
				api.post("/db/restore", formData, { headers, validateStatus: withErrors })
			);

			if (res) {
				this.hideBackupRestoreModal = true;
				restart.navigateHomeAfterRestart = true;
				this.closeConfirmModal();
				showRestarting();
			}
		},
		async resetDatabase() {
			const headers = { "X-Admin-Password": this.password };
			const res = await this.call(
				api.post("/db/reset", this.selectedReset, { headers, validateStatus })
			);

			if (res) {
				this.hideBackupRestoreModal = true;
				restart.navigateHomeAfterRestart = true;
				this.closeConfirmModal();
				showRestarting();
			}
		},
		async saveAutoBackup() {
			const headers = { "X-Admin-Password": this.password };
			const res = await this.call(
				api.post("/db/autobackup", this.autoForm, { headers, validateStatus: withErrors })
			);
			if (res) {
				this.editing = false;
				this.closeConfirmModal();
			}
		},
		async removeAutoBackup() {
			const headers = { "X-Admin-Password": this.password };
			const res = await this.call(
				api.delete("/db/autobackup", { headers, validateStatus: withErrors })
			);
			if (res) {
				this.editing = false;
				this.closeConfirmModal();
			}
		},
		async runAutoBackup() {
			const headers = { "X-Admin-Password": this.password };
			const res = await this.call(
				api.post("/db/autobackup/run", null, { headers, validateStatus: withErrors }),
				[409, 500]
			);
			if (!res) return;

			this.now = Date.now();
			this.runFailed = res.status !== 200;
			this.runDetail = "";
			if (res.status === 200) {
				this.runMessage = this.$t("config.backup.runSuccess", { file: res.data });
			} else if (res.status === 500) {
				// the failed backup is shown as last error in the status
				this.runMessage = "";
			} else {
				const err = backupError(this.$t, res.data?.error, res.data?.code);
				this.runMessage = err.message;
				this.runDetail = err.detail;
			}
			this.closeConfirmModal();
		},
		async submit() {
			switch (this.confirmType) {
				case "backup":
					return this.downloadBackup();
				case "restore":
					return this.restoreDatabase();
				case "reset":
					return this.resetDatabase();
				case "autoSave":
					return this.saveAutoBackup();
				case "autoRemove":
					return this.removeAutoBackup();
				case "autoRun":
					return this.runAutoBackup();
			}
		},
		confirmModalClose() {
			if (!this.hideBackupRestoreModal) {
				this.showModal();
			}
		},
		backupRestoreModalClosed() {
			if (this.confirmType === "") {
				this.reset();
			}
		},
	},
});
</script>
