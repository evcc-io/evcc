<template>
	<Teleport to="body">
		<div
			:id="id"
			ref="modal"
			:class="['modal', 'fade', 'text-dark', fadeClass]"
			tabindex="-1"
			role="dialog"
			:aria-hidden="isModalVisible ? 'false' : 'true'"
			:data-bs-backdrop="uncloseable ? 'static' : 'true'"
			:data-bs-keyboard="uncloseable ? 'false' : 'true'"
			:data-testid="dataTestid"
		>
			<div class="modal-dialog modal-dialog-centered" :class="sizeClass" role="document">
				<div class="modal-content">
					<div
						v-if="!hideHeader"
						class="modal-header d-flex justify-content-between align-items-start"
					>
						<h5 class="modal-title">
							<slot name="title">{{ title }}</slot>
						</h5>
						<div class="d-flex align-items-center gap-1">
							<slot name="header-actions"></slot>
							<button
								v-if="!uncloseable"
								type="button"
								class="btn-close"
								data-bs-dismiss="modal"
								aria-label="Close"
							></button>
						</div>
					</div>
					<div ref="modalBody" class="modal-body" :class="{ 'pt-0': hideHeader }">
						<slot />
					</div>
				</div>
			</div>
		</div>
	</Teleport>
</template>

<script lang="ts">
import Modal from "bootstrap/js/dist/modal";
import { defineComponent } from "vue";
import {
	registerModal,
	unregisterModal,
	onModalHide,
	onModalHidden,
	getModalFade,
	getModal,
} from "@/configModal";

export default defineComponent({
	name: "GenericModal",
	props: {
		id: String,
		title: String,
		dataTestid: String,
		uncloseable: Boolean,
		hideHeader: Boolean,
		preventDismiss: Boolean,
		size: String,
		autofocus: { type: Boolean, default: true },
		configModalName: String,
	},
	emits: ["open", "opened", "close", "closed", "dismiss", "visibilitychange"],
	data() {
		return {
			isModalVisible: false,
		};
	},
	watch: {
		preventDismiss() {
			this.applyDismissProtection();
		},
		// type picked after opening: the form replaces the focused choice button
		modalType(type, previous) {
			if (type && !previous && this.isModalVisible) this.focusFirst();
		},
	},
	computed: {
		modalType(): string | undefined {
			return this.configModalName && getModal(this.configModalName)?.type;
		},
		sizeClass() {
			return this.size ? `modal-${this.size}` : "";
		},
		fadeClass(): string {
			const fade = this.configModalName && getModalFade(this.configModalName);
			return fade ? `fade-${fade}` : "";
		},
	},
	mounted() {
		this.$refs["modal"]?.addEventListener("show.bs.modal", this.handleShow);
		this.$refs["modal"]?.addEventListener("shown.bs.modal", this.handleShown);
		this.$refs["modal"]?.addEventListener("hide.bs.modal", this.handleHide);
		this.$refs["modal"]?.addEventListener("hidden.bs.modal", this.handleHidden);
		document.addEventListener("visibilitychange", this.handleVisibilityChange);
		if (this.configModalName) {
			registerModal(this.configModalName, this.$refs["modal"] as HTMLElement);
		}
	},
	unmounted() {
		this.$refs["modal"]?.removeEventListener("show.bs.modal", this.handleShow);
		this.$refs["modal"]?.removeEventListener("shown.bs.modal", this.handleShown);
		this.$refs["modal"]?.removeEventListener("hide.bs.modal", this.handleHide);
		this.$refs["modal"]?.removeEventListener("hidden.bs.modal", this.handleHidden);
		document.removeEventListener("visibilitychange", this.handleVisibilityChange);
		if (this.configModalName) {
			unregisterModal(this.configModalName);
		}
	},
	methods: {
		handleShow() {
			this.$emit("open");
			this.isModalVisible = true;
			this.applyDismissProtection();
		},
		applyDismissProtection() {
			const el = this.$refs["modal"] as HTMLElement;
			const instance = el && Modal.getInstance(el);
			// no instance yet: applied on next show
			if (!instance) return;
			const lock = this.uncloseable || this.preventDismiss;
			// mutate instance config instead of data attributes: read at event time,
			// keeps router/theme attribute checks and nav-close behavior intact
			// @ts-expect-error bs internal
			instance._config.backdrop = lock ? "static" : true;
			// @ts-expect-error bs internal
			instance._config.keyboard = !lock;
		},
		handleShown() {
			this.$emit("opened");
			this.focusFirst();
			// bootstrap removes the attribute on show, Vue only rewrites it on state change
			(this.$refs["modal"] as HTMLElement)?.setAttribute("aria-hidden", "false");
		},
		focusFirst() {
			if (!this.autofocus) return;
			this.$nextTick(() => {
				const modalBody = this.$refs["modalBody"];
				// don't steal focus if user already interacts with the modal content
				if (modalBody?.contains(document.activeElement)) {
					return;
				}
				const firstInput = modalBody?.querySelector("input, select, button");
				if (firstInput instanceof HTMLElement) {
					firstInput.focus();
				}
			});
		},
		handleHide() {
			this.$emit("close");
			this.isModalVisible = false;
			// a focused element inside a hidden modal breaks aria-hidden
			const active = document.activeElement;
			if (active instanceof HTMLElement && this.$refs["modal"]?.contains(active)) {
				active.blur();
			}
			if (this.configModalName) {
				onModalHide(this.configModalName);
			}
		},
		handleHidden() {
			// consume hide markers even for a stale event, so they don't leak into the next cycle
			const dismissed = !!this.configModalName && onModalHidden(this.configModalName);
			// stale event from a previous close, modal was reopened while still fading out
			if (this.isModalVisible) {
				return;
			}
			this.$emit("closed");
			if (dismissed) {
				this.$emit("dismiss");
			}
		},
		open() {
			const modal = this.$refs["modal"] as HTMLElement;
			Modal.getOrCreateInstance(modal).show();
		},
		close() {
			const modal = this.$refs["modal"] as HTMLElement;
			Modal.getOrCreateInstance(modal).hide();
		},
		handleVisibilityChange() {
			if (document.visibilityState === "visible" && this.isModalVisible) {
				this.$emit("visibilitychange");
			}
		},
	},
});
</script>
