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
							:accepted="['.db', '.age']"
							required
							@file-changed="fileChanged"
						/>
					</FormRow>

					<button class="btn btn-outline-danger mt-2" :disabled="file === null">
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

const validateStatus = (code: number) => [200, 204, 401, 403, 422].includes(code);

const ENCRYPTED_MAGIC = "age-encryption.org/v1";

export default defineComponent({
	name: "BackupRestoreModal",
	components: { GenericModal, PropertyFileField, FormRow, PasswordInput },
	props: {
		authDisabled: Boolean,
		wizardPending: Boolean,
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
			confirmType: "" as "backup" | "restore" | "reset" | "",
			password: "",
			loading: false,
			iframeHint: false,
			error: "",
			hideBackupRestoreModal: false,
		};
	},
	computed: {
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
		async fileChanged(file: File) {
			this.file = file;
			this.fileEncrypted = false;
			const head = await file.slice(0, ENCRYPTED_MAGIC.length).text();
			if (this.file === file) {
				this.fileEncrypted = head === ENCRYPTED_MAGIC;
			}
		},
		async call(action: Promise<AxiosResponse>): Promise<AxiosResponse | null> {
			let r = null;
			this.loading = true;
			this.error = "";
			this.backupPasswordError = "";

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
				api.post("/db/restore", formData, { headers, validateStatus })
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
