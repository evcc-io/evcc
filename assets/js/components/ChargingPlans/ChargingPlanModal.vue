<template>
	<Teleport to="body">
		<GenericModal
			id="chargingPlanModal"
			ref="modal"
			:title="modalTitle"
			size="xl"
			data-testid="charging-plan-modal"
			@open="modalVisible"
			@closed="modalInvisible"
		>
			<div v-if="isModalVisible">
				<PlansSettings
					:id="id"
					:staticPlan="staticPlan"
					:repeatingPlans="repeatingPlans"
					:editedRepeatingPlans="editedRepeatingPlans"
					:effectiveLimitSoc="loadpoint?.effectiveLimitSoc"
					:effectivePlanTime="loadpoint?.effectivePlanTime ?? undefined"
					:effectivePlanSoc="loadpoint?.effectivePlanSoc"
					:effectivePlanStrategy="loadpoint?.effectivePlanStrategy"
					:optimizerControlled="!!loadpoint?.optimizerControlled"
					:activePlan="loadpoint?.plan"
					:planEnergy="loadpoint?.planEnergy"
					:limitEnergy="loadpoint?.limitEnergy"
					:socBasedPlanning="!!loadpoint?.socBasedPlanning"
					:socPerKwh="loadpoint?.socPerKwh"
					:rangePerSoc="loadpoint?.rangePerSoc"
					:smartCostType="smartCostType"
					:currency="currency"
					:mode="loadpoint?.mode"
					:capacity="vehicle?.capacity"
					:vehicle="vehicle"
					:vehicleLimitSoc="loadpoint?.vehicleLimitSoc"
					:planOverrun="loadpoint?.planOverrun"
					:forecast="forecast"
					@static-plan-updated="updateStaticPlan"
					@static-plan-removed="removeStaticPlan"
					@repeating-plans-updated="updateRepeatingPlans"
					@plan-strategy-updated="updatePlanStrategy"
				/>
			</div>
		</GenericModal>
	</Teleport>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import GenericModal from "../Helper/GenericModal.vue";
import PlansSettings from "./PlansSettings.vue";
import api from "@/api";
import sequential from "@/utils/sequential";
import type {
	CURRENCY,
	UiForecast,
	PlanStrategy,
	RepeatingPlan,
	SMART_COST_TYPE,
	StaticEnergyPlan,
	StaticPlan,
	StaticSocPlan,
	UiLoadpoint,
	Vehicle,
} from "@/types/evcc";

// every save sends the full list, so keep edit order
const enqueueRepeatingPlans = sequential();

export default defineComponent({
	name: "ChargingPlanModal",
	components: {
		GenericModal,
		PlansSettings,
	},
	props: {
		loadpoints: { type: Array as PropType<UiLoadpoint[]>, default: () => [] },
		vehicles: { type: Array as PropType<Vehicle[]>, default: () => [] },
		smartCostType: String as PropType<SMART_COST_TYPE>,
		currency: String as PropType<CURRENCY>,
		forecast: Object as PropType<UiForecast>,
	},
	data() {
		return {
			isModalVisible: false,
			id: undefined as string | number | undefined,
			// plans edited by the user, used until the server state follows
			pendingRepeatingPlans: undefined as
				| { vehicle?: string; plans: RepeatingPlan[] }
				| undefined,
			repeatingPlansSaves: 0,
		};
	},
	computed: {
		staticPlan(): StaticPlan | undefined {
			if (this.loadpoint?.socBasedPlanning) {
				const plan = this.vehicle?.plan as StaticSocPlan;
				if (plan) {
					return {
						soc: plan.soc,
						time: new Date(plan.time),
					};
				}
				return undefined;
			}
			if (this.loadpoint?.planEnergy && this.loadpoint?.planTime) {
				return {
					energy: this.loadpoint.planEnergy,
					time: new Date(this.loadpoint.planTime),
				};
			}
			return undefined;
		},
		loadpoint() {
			return this.loadpoints.find((loadpoint) => loadpoint.id === this.id);
		},
		vehicle() {
			return this.vehicles?.find((v) => v.name === this.loadpoint?.vehicleName);
		},
		modalTitle(): string {
			const baseTitle = this.$t("main.chargingPlan.modalTitle");
			if (this.loadpoint?.socBasedPlanning && this.vehicle) {
				return `${baseTitle}: ${this.vehicle.title}`;
			}
			return baseTitle;
		},
		apiVehicle(): string {
			return `vehicles/${this.vehicle?.name}/`;
		},
		apiLoadpoint(): string {
			return `loadpoints/${this.id}/`;
		},
		repeatingPlans(): RepeatingPlan[] {
			if (
				this.vehicle &&
				this.vehicle.repeatingPlans &&
				this.vehicle.repeatingPlans.length > 0
			) {
				return this.vehicle.repeatingPlans || [];
			}
			return [];
		},
		editedRepeatingPlans(): RepeatingPlan[] {
			const pending = this.pendingRepeatingPlans;
			return pending && pending.vehicle === this.vehicle?.name
				? pending.plans
				: this.repeatingPlans;
		},
	},
	watch: {
		repeatingPlans() {
			// may still be the result of an earlier edit
			if (!this.repeatingPlansSaves) this.pendingRepeatingPlans = undefined;
		},
	},
	methods: {
		open(loadpointId?: string | number) {
			this.id = loadpointId;
			const modalRef = this.$refs["modal"] as InstanceType<typeof GenericModal> | undefined;
			modalRef?.open();
		},
		modalVisible(): void {
			this.isModalVisible = true;
		},
		modalInvisible(): void {
			this.isModalVisible = false;
		},
		updateStaticPlan(plan: StaticPlan): void {
			const timeISO = plan.time.toISOString();
			if (this.loadpoint?.socBasedPlanning) {
				const p = plan as StaticSocPlan;
				api.post(`${this.apiVehicle}plan/soc/${p.soc}/${timeISO}`, null);
			} else {
				const p = plan as StaticEnergyPlan;
				api.post(`${this.apiLoadpoint}plan/energy/${p.energy}/${timeISO}`, null);
			}
		},
		removeStaticPlan(): void {
			if (this.loadpoint?.socBasedPlanning) {
				api.delete(`${this.apiVehicle}plan/soc`);
			} else {
				api.delete(`${this.apiLoadpoint}plan/energy`);
			}
		},
		async updateRepeatingPlans(plans: RepeatingPlan[]): Promise<void> {
			const url = `${this.apiVehicle}plan/repeating`;
			this.pendingRepeatingPlans = { vehicle: this.vehicle?.name, plans };
			this.repeatingPlansSaves++;
			try {
				await enqueueRepeatingPlans(() => api.post(url, plans));
				this.repeatingPlansSaves--;
			} catch (e) {
				console.error(e);
				this.repeatingPlansSaves--;
				if (!this.repeatingPlansSaves) this.pendingRepeatingPlans = undefined;
			}
		},
		updatePlanStrategy(strategy: PlanStrategy): void {
			if (this.loadpoint?.socBasedPlanning) {
				api.post(`${this.apiVehicle}plan/strategy`, strategy);
			} else {
				api.post(`${this.apiLoadpoint}plan/strategy`, strategy);
			}
		},
	},
});
</script>
