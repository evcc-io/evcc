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
					<div v-if="backupLocation" class="mb-3" data-testid="restore-source">
						<div class="form-check">
							<input
								id="restoreSourceFile"
								v-model="restoreSource"
								class="form-check-input"
								type="radio"
								value="file"
							/>
							<label class="form-check-label" for="restoreSourceFile">
								{{ $t("config.system.backupRestore.restore.sourceFile") }}
							</label>
						</div>
						<div class="form-check">
							<input
								id="restoreSourceFolder"
								v-model="restoreSource"
								class="form-check-input"
								type="radio"
								value="folder"
							/>
							<label class="form-check-label" for="restoreSourceFolder">
								{{ $t("config.system.backupRestore.restore.sourceFolder") }}
								<br />
								<small class="text-break">{{ backupLocation }}</small>
							</label>
						</div>
					</div>

					<FormRow
						v-if="restoreSource === 'folder'"
						id="restoreFolderFile"
						:label="$t('config.system.backupRestore.restore.labelFolderFile')"
					>
						<div
							v-if="folderFilesLoading"
							class="d-flex align-items-center gap-2"
							data-testid="restore-folder-loading"
						>
							<span
								class="spinner-border spinner-border-sm"
								role="status"
								aria-hidden="true"
							></span>
							{{ $t("config.system.backupRestore.restore.folderLoading") }}
						</div>
						<div
							v-else-if="folderFilesError"
							class="text-danger"
							data-testid="restore-folder-error"
						>
							{{ folderFilesError }}
						</div>
						<div
							v-else-if="folderFiles.length === 0"
							data-testid="restore-folder-empty"
						>
							{{ $t("config.system.backupRestore.restore.folderEmpty") }}
						</div>
						<select
							v-else
							id="restoreFolderFile"
							v-model="folderFile"
							class="form-select"
							data-testid="restore-folder-file"
						>
							<option v-for="f in folderFiles" :key="f.name" :value="f.name">
								{{ folderFileLabels[f.name] }}
							</option>
						</select>
					</FormRow>

					<FormRow
						v-else
						id="restoreFile"
						:label="$t('config.system.backupRestore.restore.labelFile')"
					>
						<PropertyFileField
							id="restoreFile"
							ref="fileInput"
							:accepted="['.db', '.gz']"
							required
							@file-changed="fileChanged"
						/>
					</FormRow>

					<button class="btn btn-outline-danger mt-2" :disabled="!restoreReady">
						{{ $t("config.system.backupRestore.restore.action") }}
					</button>
				</form>
			</div>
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

				<div
					v-if="restoreError"
					class="alert alert-danger"
					role="alert"
					data-testid="backup-restore-error"
				>
					{{ restoreError }}
				</div>

				<PasswordInput
					v-if="!authDisabled"
					v-model:password="password"
					:error="error"
					:iframe-hint="iframeHint"
				/>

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
						:class="confirmType === 'backup' ? 'btn-primary' : 'btn-danger'"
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
import { defineComponent } from "vue";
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
import { backupError } from "./backupErrors";

/** Backup file stored in the automatic backup folder. */
interface BackupFile {
	name: string;
	time: string;
}

const validateStatus = (code: number) => [200, 204, 401, 403].includes(code);

export default defineComponent({
	name: "BackupRestoreModal",
	components: { GenericModal, PropertyFileField, FormRow, PasswordInput },
	mixins: [formatter],
	props: {
		authDisabled: Boolean,
		wizardPending: Boolean,
		/** Path of the automatic backup folder, empty when not configured. */
		backupLocation: { type: String, default: "" },
	},
	data() {
		return {
			selectedReset: {
				sessions: false,
				settings: false,
				remote: false,
			},
			file: null as File | null,
			restoreSource: "file" as "file" | "folder",
			folderFiles: [] as BackupFile[],
			folderFile: "",
			folderFilesLoading: false,
			folderFilesError: "",
			confirmType: "" as "backup" | "restore" | "reset" | "",
			password: "",
			restoreError: "",
			loading: false,
			iframeHint: false,
			error: "",
			hideBackupRestoreModal: false,
		};
	},
	computed: {
		folderFileLabels(): Record<string, string> {
			// formatted in the instance time zone, the file name tells apart backups of the same minute
			const labels = this.folderFiles.map((f) => this.fmtFullDateTime(new Date(f.time)));
			return Object.fromEntries(
				this.folderFiles.map((f, i) => {
					const label = labels[i]!;
					const ambiguous = labels.indexOf(label) !== labels.lastIndexOf(label);
					return [f.name, ambiguous ? `${label} (${f.name})` : label];
				})
			);
		},
		restarting() {
			return restart.restarting;
		},
		restoreReady(): boolean {
			return this.restoreSource === "folder" ? !!this.folderFile : this.file !== null;
		},
	},
	watch: {
		restoreSource(source) {
			if (source === "folder") this.loadFolderFiles();
		},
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
			this.restoreError = "";
			this.loading = false;
			this.iframeHint = false;
			this.error = "";
		},
		resetBackupRestoreModal() {
			this.selectedReset = {
				sessions: false,
				settings: false,
				remote: false,
			};
			this.file = null;
			this.restoreSource = "file";
			this.folderFiles = [];
			this.folderFile = "";
			this.folderFilesError = "";
			restart.navigateHomeAfterRestart = false;
			this.hideBackupRestoreModal = false;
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
		openBackupRestoreConfirmModal(type: typeof this.confirmType) {
			this.resetBackupRestoreConfirmModal();
			this.backupRestoreConfirmModal().show();
			this.backupRestoreModal().hide();
			this.confirmType = type;
		},
		closeModal() {
			this.backupRestoreModal().hide();
		},
		showModal() {
			this.backupRestoreModal().show();
		},
		closeConfirmModal() {
			this.backupRestoreConfirmModal().hide();
		},
		fileChanged(file: File) {
			this.file = file;
		},
		async loadFolderFiles() {
			this.folderFilesLoading = true;
			this.folderFilesError = "";
			try {
				const res = await api.get("/config/backup/files", {
					validateStatus: (code: number) => code < 600,
				});
				if (res.status === 200) {
					this.folderFiles = res.data || [];
					this.folderFile = this.folderFiles[0]?.name || "";
				} else {
					this.folderFilesError = this.folderError(res.data, res.statusText);
				}
			} catch (err) {
				console.error(err);
				this.folderFilesError = err instanceof Error ? err.message : String(err);
			} finally {
				this.folderFilesLoading = false;
			}
		},
		folderError(data?: { error?: string; code?: string }, fallback = ""): string {
			const err = backupError(this.$t, data?.error || fallback, data?.code);
			// explained errors replace the technical message
			return err.detail
				? err.message
				: this.$t("config.system.backupRestore.restore.errorFolderUnreadable", {
						error: err.message,
					});
		},
		async call(action: Promise<AxiosResponse>): Promise<AxiosResponse | null> {
			let r = null;
			this.loading = true;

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
				} else if (res.status === 400) {
					this.restoreError = this.restoreErrorMessage(res.data?.error);
				} else if (res.status === 404) {
					this.restoreError = this.$t(
						"config.system.backupRestore.restore.errorFolderNotFound"
					);
				} else if (res.status === 500) {
					this.restoreError = res.data?.code
						? this.folderError(res.data)
						: res.data?.error || String(res.data || res.statusText);
				}
			} catch (err) {
				console.error(err);
				if (err instanceof Error) {
					this.error = err.message;
				}
			} finally {
				this.loading = false;
			}
			return r;
		},
		async downloadBackup() {
			const headers = { "X-Admin-Password": this.password };
			if (dispatchDownload("/api/db/backup", headers)) {
				this.closeConfirmModal();
				return;
			}
			const res = await this.call(
				api.get("/db/backup", { headers, responseType: "blob", validateStatus })
			);
			if (res) {
				this.closeConfirmModal();
				downloadFile(res);
			}
		},
		async restoreDatabase() {
			if (this.restoreSource === "folder") {
				await this.restoreFromFolder();
				return;
			}

			const headers = { "X-Admin-Password": this.password };
			const formData = new FormData();
			formData.append("file", this.file!);

			this.restoreError = "";
			const res = await this.call(
				api.post("/db/restore", formData, {
					headers,
					validateStatus: (code: number) => validateStatus(code) || code === 400,
				})
			);

			if (res) {
				this.hideBackupRestoreModal = true;
				restart.navigateHomeAfterRestart = true;
				this.closeConfirmModal();
				showRestarting();
			}
		},
		async restoreFromFolder() {
			const headers = { "X-Admin-Password": this.password };
			const body = { file: this.folderFile };

			this.restoreError = "";
			const res = await this.call(
				api.post("/db/restore/folder", body, {
					headers,
					validateStatus: (code: number) =>
						validateStatus(code) || [400, 404, 500].includes(code),
				})
			);

			if (res) {
				this.hideBackupRestoreModal = true;
				restart.navigateHomeAfterRestart = true;
				this.closeConfirmModal();
				showRestarting();
			}
		},
		restoreErrorMessage(error?: string): string {
			// messages match the backup package errors
			if (!error || error.startsWith("not a valid backup file")) {
				return this.$t("config.system.backupRestore.restore.errorInvalidFile");
			}
			return error;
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
		async submit() {
			if (this.confirmType === "backup") {
				await this.downloadBackup();
			} else if (this.confirmType === "restore") {
				await this.restoreDatabase();
			} else {
				await this.resetDatabase();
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
