<template>
	<div class="container px-4 safe-area-inset d-flex flex-column">
		<TopHeader :title="$t('energy.title')" />
		<div class="row flex-grow-1 d-flex">
			<main class="col-12 d-flex flex-column">
				<PeriodHeader ref="header" :loading="loading">
					<template #period>
						<div class="d-flex align-items-center gap-2">
							<div class="flex-grow-1">
								<PeriodSelector
									:period="requested.period"
									:periodOptions="periodOptions"
									@update:period="changePeriod"
								/>
							</div>
							<ValueModeToggle
								v-if="showValueMode"
								:mode="valueMode"
								@update:mode="setValueMode"
							/>
						</div>
					</template>
					<template #navigator>
						<DateNavigator
							:day="requested.day"
							:month="requested.month"
							:year="requested.year"
							:startDate="startDate"
							:showDay="showDayNavigation"
							:showMonth="showMonthNavigation"
							:showYear="showYearNavigation"
							@update-date="updateDate"
						/>
					</template>
				</PeriodHeader>

				<Card
					v-if="!hasData && !loading"
					edge-to-edge
					class="box-pull-out mb-4 text-center text-muted"
				>
					<p class="my-5">
						{{ emptyDescription }}
						<button
							v-if="!isCurrentSpan"
							type="button"
							class="btn btn-link btn-sm text-muted d-block mx-auto mt-2"
							@click="showCurrent"
						>
							{{ $t("energy.empty.showCurrent") }}
						</button>
					</p>
				</Card>
				<div v-else :class="{ stale }" :aria-busy="loading">
					<Summary
						v-if="showSummary"
						:pending="cold"
						:has-pv="framePv"
						:has-battery="summaryHasBattery"
						:has-price-tariff="hasPriceTariff"
						:has-co2-tariff="hasCo2Tariff"
						:autarky="autarky"
						:production="pvTotal"
						:consumption="consumptionTotal"
						:grid-import="gridImport"
						:flows="flows"
						:cost="flow?.cost"
						:co2="flow?.co2"
						:currency="currency"
					/>
					<Card
						:title="overviewTitle"
						edge-to-edge
						class="box-pull-out mb-4"
						:label="$t('energy.flow.overview')"
						data-anchor
					>
						<template #actions>
							<IconSelectGroup>
								<IconSelectItem
									v-for="option in overviewOptions"
									:key="option.value"
									:active="overview === option.value"
									:title="option.name"
									@click="settings.energyOverview = option.value"
								>
									<component :is="option.icon" />
								</IconSelectItem>
							</IconSelectGroup>
						</template>
						<!-- the sankey fills the height of the bar chart with its legend, so toggling does not jump -->
						<div v-if="overview === OVERVIEW_VIEW.FLOW" class="fill-stack">
							<div class="invisible">
								<div :style="{ height: `${OVERVIEW_HEIGHT}px` }"></div>
								<LegendList class="mt-4" :legends="stackLegends" />
							</div>
							<div v-if="cold" class="skeleton-chart"></div>
							<FlowChart
								v-else
								:flows="flowChartFlows"
								:totals="flowChartTotals"
								:currency="currency"
								:currency-mode="overviewCurrency"
							/>
						</div>
						<template v-else>
							<GroupChart
								group="meter"
								:color="colors.grid || ''"
								:series="stackSeries"
								:stack-through="overview === OVERVIEW_VIEW.USAGE"
								:period="effectivePeriod"
								:from="from"
								:to="to"
								single-value
								:height="OVERVIEW_HEIGHT"
								stacked
								auto-range
								:upper-label="
									overviewCurrency
										? $t('energy.chart.cost')
										: $t('energy.flow.pv')
								"
								:lower-label="
									overviewCurrency
										? $t('energy.chart.credit')
										: $t('energy.flow.withdrawal')
								"
								:currency="currency"
								:currency-mode="overviewCurrency"
								@slot="drillDown"
							/>
							<LegendList class="mt-4" :legends="stackLegends" />
						</template>
					</Card>
					<template v-if="cold">
						<Card
							v-for="card in frameCards"
							:key="card.key"
							:title="card.title"
							edge-to-edge
							class="box-pull-out mb-4"
						>
							<template #icon>
								<component :is="card.icon" v-if="card.icon" />
								<VehicleIcon v-else name="heater" />
							</template>
							<template #stats>
								<StatRow :stats="card.stats" inline />
							</template>
							<GroupChart
								:group="card.key"
								color=""
								:height="card.height"
								:period="effectivePeriod"
								:from="from"
								:to="to"
							/>
							<!-- the legend's line -->
							<div class="mt-4"><span class="skeleton-value"></span></div>
						</Card>
					</template>
					<Card
						v-if="hasGrid"
						id="energy-grid"
						:title="$t('energy.grid.title')"
						edge-to-edge
						class="box-pull-out mb-4"
						data-anchor
					>
						<template #icon>
							<shopicon-regular-powersupply></shopicon-regular-powersupply>
						</template>
						<template #stats>
							<GridStats
								:import-energy="gridImport"
								:export-energy="gridExport"
								:cost="flow?.cost"
								:currency="currency"
								:currency-mode="gridCurrency"
								:currency-sign="gridCurrencySign"
								:plot-sign="!gridDaily"
								:direction="gridDaily ? gridDirection : undefined"
								@update:direction="setGridDirection"
							/>
						</template>
						<template v-if="!isDay" #actions>
							<EntityChartToggle
								:chart="entityChart"
								@update:chart="setEntityChart"
							/>
						</template>
						<PatternChart
							v-if="gridDaily"
							:series="gridDaily"
							:color="gridDailyColor"
							:period="effectivePeriod"
							:from="from"
							:to="to"
							:currency="currency"
							:currency-mode="gridCurrency"
							:height="gridDailyHeight"
						/>
						<GroupChart
							v-else
							group="grid"
							:color="colors.grid || ''"
							:series="gridSeries"
							:upper-label="
								gridCurrency ? $t('energy.grid.import') : $t('energy.grid.export')
							"
							:lower-label="
								gridCurrency ? $t('energy.grid.export') : $t('energy.grid.import')
							"
							:prices="chartPrices"
							:currency="currency"
							:currency-mode="gridCurrency"
							:height="200"
							:period="effectivePeriod"
							:from="from"
							:to="to"
							@slot="drillDown"
						/>
						<LegendList class="mt-4" :legends="gridLegends" @focus="focusGridLegend" />
					</Card>
					<Card
						v-if="pvSeries.length"
						:title="productionTitle"
						:parent="productionParent"
						:parent-static="!focusedPvSeries"
						edge-to-edge
						class="box-pull-out mb-4"
						:label="$t('energy.production.title')"
						data-anchor
						@parent="clearFocusPv"
					>
						<template #icon>
							<shopicon-regular-sun></shopicon-regular-sun>
						</template>
						<template #stats>
							<StatRow
								:key="currencyMode ? 'currency' : 'energy'"
								:stats="productionStats"
								inline
								:selected="forecastSelected"
								@select="toggleForecastGap"
							/>
						</template>
						<template v-if="!isDay" #actions>
							<EntityChartToggle
								:chart="entityChart"
								@update:chart="setEntityChart"
							/>
						</template>
						<PatternChart
							v-if="pvDaily"
							:series="pvDaily"
							:color="groupColor('pv')"
							:period="effectivePeriod"
							:from="from"
							:to="to"
							:currency="currency"
							:currency-mode="currencyMode"
							:height="260"
						/>
						<GroupChart
							v-else
							group="pv"
							:color="groupColor('pv')"
							:series="pvSeries"
							:overlay="forecastSeries"
							:overlay-color="groupColor('forecast')"
							:overlay-label="$t('energy.group.forecast')"
							:show-overlay="hasForecast && focusedPv === null && !currencyMode"
							:overlay-gap="showForecastGap && !currencyMode"
							:currency="currency"
							:currency-mode="currencyMode"
							:height="260"
							:focused-entity="focusedPv"
							:period="effectivePeriod"
							:from="from"
							:to="to"
							:on-entity="pickPv"
							@slot="drillDown"
						/>
						<LegendList
							v-if="productionLegends.length"
							class="mt-4"
							:legends="productionLegends"
							@focus="toggleFocusPv"
						/>
					</Card>
					<EntityGroup
						v-if="batteries.length"
						group="battery"
						:title="$t('energy.group.battery')"
						:entities="batteries"
						:colors="batteryColors"
						:daily="batteryDaily"
						:period="effectivePeriod"
						:from="from"
						:to="to"
						:chart="entityChart"
						:direction="batteryDirection"
						:value-mode="valueMode"
						:show-value-mode="showValueMode"
						:currency="currency"
						@update:chart="setEntityChart"
						@update:direction="setBatteryDirection"
						@drill="drillDown"
					>
						<template #icon>
							<shopicon-regular-batterythreequarters></shopicon-regular-batterythreequarters>
						</template>
					</EntityGroup>
					<EntityGroup
						v-for="lps in loadpointGroups"
						:key="lps.key"
						group="loadpoint"
						:title="lps.title"
						:entities="lps.entities"
						:colors="loadpointColors"
						:device-colors="deviceColors"
						:flows="flow?.entities"
						:flow-sources="flowSources"
						:daily="loadpointDaily"
						:period="effectivePeriod"
						:from="from"
						:to="to"
						:currency="currency"
						:value-mode="valueMode"
						:show-value-mode="showValueMode"
						:chart="entityChart"
						:group-chart="groupChart"
						@update:chart="setEntityChart"
						@update:group-chart="setGroupChart"
						@drill="drillDown"
						@sources="showSources"
						@sources-change="refreshSources"
					>
						<template #icon>
							<LoadpointIcon v-if="lps.key === 'charging'" />
							<VehicleIcon v-else name="heater" />
						</template>
					</EntityGroup>
					<Card
						v-if="consumers.length"
						:title="consumer ? '' : $t('energy.group.consumer')"
						edge-to-edge
						class="box-pull-out mb-4"
						:label="$t('energy.group.consumer')"
						data-anchor="consumers"
					>
						<template #icon><shopicon-regular-home></shopicon-regular-home></template>
						<template v-if="!consumer" #actions>
							<EntityChartToggle
								grouped
								:chart="groupChart"
								@update:chart="setGroupChart"
							/>
						</template>
						<template v-if="!consumer" #stats>
							<StatRow
								:key="currencyMode ? 'currency' : 'energy'"
								:stats="consumersStats"
								inline
							/>
						</template>
						<template v-if="!consumer" #ring>
							<SourcesButton :rows="homeSources" @click="showHomeSources" />
						</template>
						<EntityDetail
							v-if="consumer"
							data-testid="consumer-detail"
							:parent="$t('energy.group.consumer')"
							:pickable="consumerPickable"
							:device-color="deviceColors[consumerTitle] || ''"
							sink="home"
							:flows="consumerFlows"
							:title="consumerTitle"
							:color="consumerColor"
							:series="consumerSeries ?? undefined"
							:period="effectivePeriod"
							:from="from"
							:to="to"
							:currency="currency"
							:currency-mode="currencyMode"
							:daily="consumerDaily ?? undefined"
							:chart="entityChart"
							:flow-sources="flowSources"
							@update:chart="setEntityChart"
							@drill="drillDown"
							@sources="showSources"
							@sources-change="refreshSources"
							@close="selectConsumer(null)"
						>
							<template #icon>
								<shopicon-regular-home></shopicon-regular-home>
							</template>
						</EntityDetail>
						<GroupChart
							v-else-if="groupChart === GROUP_CHART.BARS"
							group="consumer"
							:color="groupColor('consumer')"
							:series="consumerStack"
							:height="200"
							:period="effectivePeriod"
							:from="from"
							:to="to"
							:currency="currency"
							:currency-mode="currencyMode"
							:on-entity="selectConsumerSeries"
							@slot="drillDown"
						/>
						<EntityTreemap
							v-else
							:tiles="consumerShares"
							:currency="currency"
							:currency-mode="currencyMode"
							@select="selectConsumer"
						/>
						<LegendList
							class="mt-4"
							:legends="consumerLegends"
							:device-colors="deviceColors"
							columns
							@focus="selectConsumerLegend"
						/>
					</Card>
					<!-- no individual consumers: the house consumption alone, nothing to break down -->
					<Card
						v-else-if="homeEnergy > 0"
						edge-to-edge
						class="box-pull-out mb-4"
						:label="$t('energy.group.consumer')"
						data-anchor="consumers"
					>
						<EntityDetail
							sink="home"
							:flows="consumerFlows"
							:title="consumerTitle"
							:color="consumerColor"
							:series="consumerSeries ?? undefined"
							:period="effectivePeriod"
							:from="from"
							:to="to"
							:currency="currency"
							:currency-mode="currencyMode"
							:daily="consumerDaily ?? undefined"
							:chart="entityChart"
							:flow-sources="flowSources"
							@update:chart="setEntityChart"
							@drill="drillDown"
							@sources="showSources"
							@sources-change="refreshSources"
						/>
					</Card>
					<MetersCard
						v-if="meters.length"
						:meters="meters"
						:colors="meterColors"
						:device-colors="deviceColors"
						:period="effectivePeriod"
						:from="from"
						:to="to"
						@drill="drillDown"
					/>
				</div>
				<SourcesModal
					ref="sourcesModal"
					:title="sourcesDetail.title"
					:period="periodLabel"
					:rows="sourcesDetail.rows"
					:currency="currency"
				/>
				<div v-if="hasData" class="d-flex align-items-baseline gap-2 mb-3">
					<DownloadButton :label="$t('general.download')" :href="downloadHref" />
				</div>
			</main>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import Header from "../components/Top/Header.vue";
import Card from "../components/Helper/Card.vue";
import "@h2d2/shopicons/es/regular/powersupply";
import "@h2d2/shopicons/es/regular/sun";
import "@h2d2/shopicons/es/regular/home";
import VehicleIcon from "../components/VehicleIcon";
import SourcesButton from "../components/Energy/SourcesButton.vue";
import "@h2d2/shopicons/es/regular/batterythreequarters";
import DownloadButton from "../components/Helper/DownloadButton.vue";
import PeriodSelector from "../components/Sessions/PeriodSelector.vue";
import DateNavigator from "../components/Sessions/DateNavigator.vue";
import PeriodHeader from "../components/Sessions/PeriodHeader.vue";
import FlowChart from "../components/Energy/FlowChart.vue";
import GroupChart, { stepAlpha } from "../components/Energy/GroupChart.vue";
import LegendList from "../components/Sessions/LegendList.vue";
import type { Legend } from "../components/Sessions/types";
import IconSelectGroup from "../components/Helper/IconSelectGroup.vue";
import IconSelectItem from "../components/Helper/IconSelectItem.vue";
import BarChartIcon from "../components/MaterialIcon/BarChart.vue";
import LoadpointIcon from "../components/MaterialIcon/Loadpoint.vue";
import SankeyIcon from "../components/MaterialIcon/Sankey.vue";
import PlugIcon from "../components/MaterialIcon/Plug.vue";
import { groupColor } from "../components/Energy/groups";
import { adjustedSolar } from "@/utils/forecast";
import { SLOT_MS, daysInMonth, fromParts, dateParts } from "@/utils/time";
import StatRow from "../components/Energy/StatRow.vue";
import GridStats from "../components/Energy/GridStats.vue";
import Summary from "../components/Energy/Summary.vue";
import EntityTreemap from "../components/Energy/EntityTreemap.vue";
import EntityDetail from "../components/Energy/EntityDetail.vue";
import EntityGroup from "../components/Energy/EntityGroup.vue";
import PatternChart from "../components/Energy/PatternChart.vue";
import { PANEL_EXTRA, priceVaries } from "../components/Energy/subPanel";
import EntityChartToggle from "../components/Energy/EntityChartToggle.vue";
import ValueModeToggle from "../components/Energy/ValueModeToggle.vue";
import {
	entityFlows,
	pricedSinkCost,
	sinkCost,
	sinkPrice,
	sourceBreakdown,
	splitLoadpointFlows,
	sumEnergy,
	sumSeries,
	type SourceRow,
} from "../components/Energy/mix";
import { attachCosts, othersCost } from "../components/Energy/costs";
import {
	hasPricedFlow,
	pricedFlowCost,
	productionCost,
	productionSplit,
} from "../components/Energy/overview";
import { usageSplit } from "../components/Energy/usage";
import {
	currencyChartSign,
	currencyDirectionValue,
	currencySeriesValue,
} from "../components/Energy/currencyPlot";
import MetersCard from "../components/Energy/MetersCard.vue";
import SourcesModal from "../components/Energy/SourcesModal.vue";
import type { HistorySeries, HistorySlot } from "../components/Energy/GroupChart.vue";
import colors, { batteryColor, darken, deviceColorMap, resolveColors } from "../colors";
import { PERIODS } from "../components/Sessions/types";
import {
	ENTITY_CHART,
	GROUP_CHART,
	OVERVIEW_VIEW,
	VALUE_MODE,
	type ConsumerEnergy,
	type TreemapTile,
	type Flow,
	type ChartFlow,
	type FlowBucket,
	type FlowResult,
	type FlowSource,
	type StatItem,
	type PriceBand,
	type SourcesDetail,
	type PriceOverlay,
	type TariffSlot,
	OTHERS,
	pendingStat,
} from "../components/Energy/types";
import type { DeviceColors, UiSolarDetails } from "@/types/evcc";
import { CURRENCY } from "@/types/evcc";
import api from "../api";
import settings from "../settings";
import formatter from "../mixins/formatter";
import store from "../store";

const ENERGY_PERIODS = [PERIODS.DAY, PERIODS.MONTH, PERIODS.YEAR];
const OVERVIEW_HEIGHT = 300;

interface Span {
	period: PERIODS;
	year: number;
	month: number;
	day: number;
	from: Date;
	to: Date;
}

// the route's period with today filling the gaps
function resolveSpan(period?: PERIODS, y?: number, m?: number, d?: number): Span {
	const now = dateParts(new Date());
	const p = period && ENERGY_PERIODS.includes(period) ? period : PERIODS.DAY;
	const year = y ?? now.year;
	const month = m ?? now.month + 1;
	const day = Math.min(d ?? now.day, daysInMonth(year, month));
	const from =
		p === PERIODS.DAY
			? fromParts(year, month - 1, day)
			: p === PERIODS.YEAR
				? fromParts(year, 0, 1)
				: fromParts(year, month - 1, 1);
	return { period: p, year, month, day, from, to: shiftPeriod(p, from, 1) };
}

function aggregateOf(period: PERIODS): string {
	switch (period) {
		case PERIODS.DAY:
			return "15m";
		case PERIODS.MONTH:
			return "day";
		default:
			return "month";
	}
}

function shiftPeriod(period: PERIODS, from: Date, offset: number): Date {
	const { year, month, day } = dateParts(from);
	switch (period) {
		case PERIODS.DAY:
			return fromParts(year, month, day + offset);
		case PERIODS.YEAR:
			return fromParts(year + offset, 0, 1);
		case PERIODS.MONTH:
		default:
			return fromParts(year, month + offset, 1);
	}
}

export default defineComponent({
	name: "Energy",
	components: {
		LoadpointIcon,
		TopHeader: Header,
		Card,
		DownloadButton,
		PeriodSelector,
		DateNavigator,
		PeriodHeader,
		FlowChart,
		GroupChart,
		LegendList,
		IconSelectGroup,
		IconSelectItem,
		StatRow,
		GridStats,
		Summary,
		EntityTreemap,
		EntityDetail,
		EntityGroup,
		VehicleIcon,
		SourcesButton,
		PatternChart,
		EntityChartToggle,
		ValueModeToggle,
		MetersCard,
		SourcesModal,
	},
	mixins: [formatter],
	props: {
		day: { type: Number, default: undefined },
		month: { type: Number, default: undefined },
		year: { type: Number, default: undefined },
		period: { type: String as PropType<PERIODS>, default: undefined },
		consumer: { type: String, default: null },
		offline: Boolean,
	},
	data() {
		return {
			flow: null as FlowResult | null,
			tariffs: [] as TariffSlot[],
			series: [] as HistorySeries[],
			// daily buckets for the calendar, only fetched for year and total
			dailySeries: [] as HistorySeries[],
			patternBuckets: [] as FlowBucket[],
			settings,
			colors,
			OVERVIEW_VIEW,
			GROUP_CHART,
			OVERVIEW_HEIGHT,
			loading: false,
			// the period on screen, follows the route once its data is in: content of the
			// previous period keeps its own axes until then
			shown: resolveSpan(this.period, this.year, this.month, this.day),
			// the scroll position is held until this time, see holdScroll
			holdUntil: 0,
			holdStop: null as (() => void) | null,
			focusedPv: null as number | null,
			// the forecast picked: the chart shows where it missed the production
			forecastGap: false,
			sourcesDetail: { owner: "", title: "", rows: [] } as SourcesDetail,
		};
	},
	head() {
		return { title: this.$t("energy.title") };
	},
	computed: {
		// computed, the time zone arrives after the page is created
		startDate(): Date {
			return fromParts(2020, 0, 1);
		},
		currency(): CURRENCY {
			return store.state.currency || CURRENCY.EUR;
		},
		historyUpdated(): string | undefined {
			return store.state.historyUpdated;
		},
		flows(): Flow[] {
			return this.flow?.flows || [];
		},
		// any metered energy in the period, the flows alone may be empty for partial setups
		hasData(): boolean {
			return this.series.some((s) =>
				s.data.some((slot) => slot.energy > 0 || slot.returnEnergy > 0)
			);
		},
		isCurrentSpan(): boolean {
			const now = new Date();
			return this.requested.from <= now && now < this.requested.to;
		},
		emptyDescription(): string {
			const key = this.isCurrentSpan ? "descriptionCurrent" : "description";
			return this.$t(`energy.empty.${key}`);
		},
		cold(): boolean {
			return this.loading && !this.hasData;
		},
		stale(): boolean {
			return this.loading && this.hasData;
		},
		framePv(): boolean {
			return !!store.state.pv?.length;
		},
		frameBattery(): boolean {
			return !!store.state.battery?.devices?.length;
		},
		showSummary(): boolean {
			return this.cold ? this.framePv || this.frameBattery : this.hasSummary;
		},
		summaryHasBattery(): boolean {
			return this.cold ? this.frameBattery : this.batteries.length > 0;
		},
		// first load: the cards the configured devices are expected to fill, with the
		// stats every site with that device gets and a subline where one follows
		frameCards(): {
			key: string;
			title: string;
			height: number;
			icon: string;
			stats: StatItem[];
		}[] {
			const { grid, pv, battery, loadpoints = [] } = store.state;
			const wait = (key: string, label: string, sub = "") =>
				pendingStat(key, this.$t(label), sub);
			const cost = this.hasPriceTariff ? "…" : "";
			const consumed = (label: string) => [
				wait("energy", label, cost),
				...(cost
					? [
							{
								...wait("cost", "energy.consumers.cost"),
								label: `ø ${this.$t("energy.consumers.cost")}`,
								unit: "/kWh",
							},
						]
					: []),
			];
			const cards = [
				{
					show: !!grid,
					key: "grid",
					title: "energy.grid.title",
					height: 200,
					icon: "shopicon-regular-powersupply",
					stats: [
						wait("gridExport", "energy.direction.grid.returnEnergy", cost),
						wait("gridImport", "energy.direction.grid.energy", cost),
					],
				},
				{
					show: !!pv?.length,
					key: "pv",
					title: "energy.production.title",
					height: 260,
					icon: "shopicon-regular-sun",
					stats: [
						wait("energy", "energy.production.produced"),
						wait("selfConsumed", "energy.production.selfConsumed", "…"),
					],
				},
				{
					show: !!battery?.devices?.length,
					key: "battery",
					title: "energy.group.battery",
					height: 200,
					icon: "shopicon-regular-batterythreequarters",
					stats: [
						wait("charged", "energy.battery.charged"),
						wait("discharged", "energy.battery.discharged"),
					],
				},
				{
					show: loadpoints.some((lp) => !lp.chargerFeatureHeating),
					key: "charging",
					title: "energy.flow.charging",
					height: 200,
					icon: "LoadpointIcon",
					stats: consumed("energy.direction.loadpoint.energy"),
				},
				{
					show: loadpoints.some((lp) => lp.chargerFeatureHeating),
					key: "heating",
					title: "energy.flow.heating",
					height: 200,
					icon: "",
					stats: consumed("energy.direction.heating.energy"),
				},
			];
			return cards.filter((c) => c.show).map((c) => ({ ...c, title: this.$t(c.title) }));
		},
		deviceColors(): DeviceColors {
			return deviceColorMap(store.state.deviceColors);
		},
		entityTotals(): Record<string, ConsumerEnergy[]> {
			const out: Record<string, ConsumerEnergy[]> = {};
			for (const s of this.series) {
				const energy = s.data.reduce((acc, slot) => acc + slot.energy, 0);
				(out[s.group] ||= []).push({ title: s.title, energy });
			}
			return out;
		},
		// each consumer priced by the slots it ran in
		consumers(): ConsumerEnergy[] {
			return (this.entityTotals["consumer"] || []).map((e) => ({
				...e,
				cost: this.consumerCost(e.title),
			}));
		},
		homeEnergy(): number {
			return (this.entityTotals["home"] || []).reduce((acc, e) => acc + e.energy, 0);
		},
		// priced home energy at its slot costs, same basis as the charts
		consumersStats(): StatItem[] {
			const cost = sinkCost(this.flows, "home").energy
				? sinkCost(this.flows, "home").cost
				: undefined;
			const moneyFirst = this.currencyMode && cost !== undefined;
			const list: StatItem[] = [
				{
					key: "energy",
					label: this.$t("energy.direction.consumer.energy"),
					number: moneyFirst ? cost : this.homeEnergy,
					format: moneyFirst
						? (v: number) => this.fmtMoneyWithSymbol(v, this.currency)
						: (v: number) => this.fmtKWh(v),
					sub: moneyFirst
						? this.fmtKWh(this.homeEnergy)
						: cost === undefined
							? ""
							: this.fmtMoneyWithSymbol(cost, this.currency),
				},
			];
			if (this.homePrice !== undefined) {
				list.push({
					key: "cost",
					label: `ø ${this.$t("energy.consumers.cost")}`,
					unit: "/kWh",
					number: this.homePrice,
					format: (v: number) => this.fmtPricePerKWh(v, this.currency, true),
				});
			}
			return list;
		},
		homeSourcesDetail(): SourcesDetail {
			return {
				owner: "home",
				title: this.$t("energy.group.consumer"),
				rows: this.homeSources,
			};
		},
		homeSources(): SourceRow[] {
			return sourceBreakdown(this.flows, "home", this.homeEnergy, this.flowSources);
		},
		// the selected day, month or year
		periodLabel(): string {
			switch (this.effectivePeriod) {
				case PERIODS.DAY:
					return this.fmtDayMonthYear(this.from);
				case PERIODS.MONTH:
					return this.fmtMonthYear(this.from);
				default:
					return String(dateParts(this.from).year);
			}
		},
		// sources with an entity, in attribution order
		flowSources(): FlowSource[] {
			const sources: FlowSource[] = [];
			if (this.pvSeries.length) sources.push("pv");
			if (this.batteries.length) sources.push("battery");
			if (this.hasGrid) sources.push("grid");
			return sources;
		},
		// average price of home consumption over its priced slots
		homePrice(): number | undefined {
			return sinkPrice(this.flows, "home");
		},
		othersCost(): number | undefined {
			return this.consumerCost(OTHERS);
		},
		// the consumer in detail, Others being all of home when there is none to pick from
		consumerFlows(): Flow[] {
			return entityFlows(this.flow?.entities, "consumer", this.activeConsumer ?? "");
		},
		// unknown stored values fall back to the bars
		groupChart(): GROUP_CHART {
			const stored = settings.energyGroupChart as GROUP_CHART;
			return Object.values(GROUP_CHART).includes(stored) ? stored : GROUP_CHART.BARS;
		},
		// the consumers over time, read from the top like the legend: others, then
		// the largest down to the smallest
		consumerStack(): HistorySeries[] {
			const palette = this.consumerPalette;
			const stack = this.withData("consumer")
				.map((s) => ({ ...s, color: palette[s.title] || "" }))
				.sort((a, b) => sumEnergy(a) - sumEnergy(b) || b.title.localeCompare(a.title));
			const others = this.othersOf(this.series);
			return others && this.others > 0 ? [...stack, others] : stack;
		},
		// what each consumer and the rest of the house took, the largest first
		consumerShares(): (TreemapTile & { cost?: number })[] {
			const palette = this.consumerPalette;
			const list = this.consumers
				.filter((e) => e.energy > 0)
				.map((e) => ({
					key: e.title,
					name: e.title,
					value: e.energy,
					cost: e.cost,
					color: palette[e.title] || "",
				}));
			if (this.others > 0) {
				list.push({
					key: OTHERS,
					name: this.$t("energy.consumers.others"),
					value: this.others,
					cost: this.othersCost,
					color: colors.muted || "",
				});
			}
			return list.sort((a, b) => b.value - a.value);
		},
		consumerLegends(): Legend[] {
			return this.consumerShares.map((t) => ({
				label: t.name,
				color: t.color,
				value:
					t.cost === undefined
						? this.fmtKWh(t.value)
						: this.currencyMode
							? [this.fmtMoneyWithSymbol(t.cost, this.currency), this.fmtKWh(t.value)]
							: [
									this.fmtKWh(t.value),
									this.fmtMoneyWithSymbol(t.cost, this.currency),
								],
				// pickable only for real devices, "Others" keeps the muted color
				id: t.key === OTHERS ? undefined : t.key,
				focusable: true,
				focusKey: t.key,
				dim: !!this.consumer && this.consumer !== t.key,
			}));
		},
		// the consumer shown in detail: the selected one, or all of the house
		// consumption when there are no individual consumers to pick from
		activeConsumer(): string | null {
			return this.consumers.length ? this.consumer : OTHERS;
		},
		consumerTitle(): string {
			if (!this.consumers.length) return this.$t("energy.group.consumer");
			return this.activeConsumer === OTHERS
				? this.$t("energy.consumers.others")
				: (this.activeConsumer ?? "");
		},
		consumerPickable(): boolean {
			return this.activeConsumer !== OTHERS;
		},
		consumerColor(): string {
			if (this.activeConsumer === OTHERS) return colors.muted || "";
			return this.consumerPalette[this.activeConsumer ?? ""] || "";
		},
		// sorted so a consumer keeps its color across periods
		consumerPalette(): Record<string, string> {
			return resolveColors(this.consumers.map((e) => e.title).sort(), this.deviceColors);
		},
		consumerSeries(): HistorySeries | null {
			return this.entitySeries(this.series);
		},
		// unknown stored values fall back to the default
		overview(): OVERVIEW_VIEW {
			const stored = settings.energyOverview as OVERVIEW_VIEW;
			return Object.values(OVERVIEW_VIEW).includes(stored) ? stored : OVERVIEW_VIEW.OVERVIEW;
		},
		isDay(): boolean {
			return this.effectivePeriod === PERIODS.DAY;
		},
		overviewOptions(): { value: OVERVIEW_VIEW; name: string; icon: object }[] {
			return [
				{
					value: OVERVIEW_VIEW.OVERVIEW,
					icon: BarChartIcon,
					name: this.$t("energy.flow.overview"),
				},
				{ value: OVERVIEW_VIEW.USAGE, icon: PlugIcon, name: this.$t("energy.flow.usage") },
				{ value: OVERVIEW_VIEW.FLOW, icon: SankeyIcon, name: this.$t("energy.flow.title") },
			];
		},
		overviewTitle(): string {
			return this.overviewOptions.find((o) => o.value === this.overview)?.name || "";
		},
		// the buckets every stack is built on: union of all series, a newly added
		// meter alone would only cover the slots since it was added
		flowSlots(): HistorySlot[] {
			const slots = new Map<string, HistorySlot>();
			for (const s of this.series) {
				if (s.group === "forecast") continue;
				for (const slot of s.data) {
					if (!slots.has(slot.start)) slots.set(slot.start, slot);
				}
			}
			return [...slots.values()].sort((a, b) => a.start.localeCompare(b.start));
		},
		stackSeries(): HistorySeries[] {
			return this.overview === OVERVIEW_VIEW.USAGE ? this.usageSeries : this.flowSeries;
		},
		// usage: the overview's column, from minus import and discharge up to production,
		// as one stack of sinks running through the baseline. Consumption sits below the
		// other sinks when it alone covers the withdrawal, otherwise above them: two
		// series, one of them empty per slot. Export on top
		usageSeries(): HistorySeries[] {
			const pv = this.slotSum("pv", "energy");
			const gridIn = this.slotSum("grid", "energy");
			const gridOut = this.slotSum("grid", "returnEnergy");
			const batOut = this.slotSum("battery", "returnEnergy");
			const home = this.slotSum("home", "energy");
			const perEntity = (s: HistorySeries) => {
				const m = new Map(s.data.map((slot) => [slot.start, slot.energy]));
				return (t: string) => m.get(t) || 0;
			};
			const lps = this.loadpoints.map(perEntity);
			const bats = this.batteries.map(perEntity);
			const slots = this.flowSlots;
			const input = slots.map(({ start: t }) => ({
				pv: pv(t),
				gridIn: gridIn(t),
				gridOut: gridOut(t),
				batOut: batOut(t),
				home: home(t),
				bats: bats.map((b) => b(t)),
				lps: lps.map((l) => l(t)),
			}));
			const rows = usageSplit(input);
			// per slot each sink's share above and below the baseline in stack order
			const bands = rows.map((r, t) => {
				const withdrawal = input[t]!.gridIn + input[t]!.batOut;
				let level = -withdrawal;
				const band = (a: number) => {
					const start = level;
					level += a;
					return [
						Math.max(0, level) - Math.max(0, start),
						Math.min(0, level) - Math.min(0, start),
					];
				};
				const low = r.home >= withdrawal;
				return [
					band(low ? r.home : 0),
					...r.lps.map(band),
					...r.bats.map(band),
					band(low ? 0 : r.home),
					band(r.export),
				];
			});
			const homeEntry: [string, string] = [this.$t("energy.flow.home"), colors.muted || ""];
			const entries: [string, string][] = [
				homeEntry,
				...this.loadpoints.map((s): [string, string] => [
					s.title,
					this.loadpointColors[s.title] || "",
				]),
				...this.batteries.map((s, i): [string, string] => [s.title, batteryColor(i)]),
				homeEntry,
				[this.$t("energy.flow.export"), colors.export || ""],
			];
			const bucketFlows = (t: string) =>
				(this.flow?.buckets || []).find((b) => Date.parse(b.start) === Date.parse(t))
					?.flows || [];
			const sinkCost = slots.map(({ start: t }, i) => {
				const flows = bucketFlows(t);
				const row = rows[i]!;
				const lpEnergy = row.lps.reduce((acc, v) => acc + v, 0);
				const batEnergy = row.bats.reduce((acc, v) => acc + v, 0);
				const home = pricedFlowCost(flows, (f) => f.to === "home");
				const exported = pricedFlowCost(flows, (f) => f.to === "export");
				const loadpoint = pricedFlowCost(flows, (f) => f.to === "loadpoint");
				const battery = pricedFlowCost(flows, (f) => f.to === "battery");
				return {
					home,
					export: exported,
					lps: row.lps.map((energy) =>
						lpEnergy && loadpoint !== undefined
							? (loadpoint * energy) / lpEnergy
							: undefined
					),
					bats: row.bats.map((energy) =>
						batEnergy && battery !== undefined
							? (battery * energy) / batEnergy
							: undefined
					),
					homeEnergy: row.home,
					exportEnergy: row.export,
					lpEnergy: row.lps,
					batEnergy: row.bats,
				};
			});
			const homeHi = 1 + this.loadpoints.length + this.batteries.length;
			return entries.map(([title, color], i) => ({
				title,
				group: "meter",
				color,
				// both consumption series are one entity in the tooltip
				paletteIndex: title === homeEntry[0] ? 0 : i,
				data: slots.map((slot, t) => {
					const [energy, returnEnergy] = bands[t]![i]!;
					const costs = sinkCost[t]!;
					let total = costs.export;
					let drawn = costs.exportEnergy;
					if (i === 0 || i === homeHi) {
						total = costs.home;
						drawn = costs.homeEnergy;
					} else if (i < 1 + this.loadpoints.length) {
						total = costs.lps[i - 1]!;
						drawn = costs.lpEnergy[i - 1]!;
					} else if (i < homeHi) {
						const b = i - 1 - this.loadpoints.length;
						total = costs.bats[b]!;
						drawn = costs.batEnergy[b]!;
					}
					const amount = drawn && total !== undefined ? total : undefined;
					// currency: export revenue is a credit, every sink is a cost.
					// The second consumption series stays empty so the cost is not doubled.
					const money =
						amount === undefined
							? {}
							: i === entries.length - 1
								? { cost: amount }
								: i === homeHi
									? {}
									: { returnCost: amount };
					return {
						start: slot.start,
						end: slot.end,
						energy,
						returnEnergy,
						...money,
					};
				}),
			}));
		},
		// per bucket: production above the axis split into direct use, battery charging
		// and grid export; below the axis what production could not cover, battery
		// discharge and grid import. Consumption is direct use plus the bands below.
		flowSeries(): HistorySeries[] {
			const slots = this.flowSlots;
			const pv = this.slotSum("pv", "energy");
			const gridIn = this.slotSum("grid", "energy");
			const batOut = this.slotSum("battery", "returnEnergy");
			const flows = new Map(
				(this.flow?.buckets || []).map((b) => [Date.parse(b.start), b.flows])
			);
			const build = (
				title: string,
				color: string,
				up: (start: string) => number,
				down: (start: string) => number = () => 0,
				upCost: (start: string) => number | undefined = () => undefined,
				downCost: (start: string) => number | undefined = () => undefined
			) => ({
				title,
				group: "meter",
				color,
				data: slots.map((slot) => ({
					start: slot.start,
					end: slot.end,
					energy: up(slot.start),
					returnEnergy: down(slot.start),
					cost: upCost(slot.start),
					returnCost: downCost(slot.start),
				})),
			});
			const bucket = (t: string) => flows.get(Date.parse(t)) || [];
			const split = (t: string) => productionSplit({ pv: pv(t), flows: bucket(t) });
			const money = (t: string) =>
				hasPricedFlow(bucket(t), (f) => f.from === "pv")
					? productionCost({ pv: pv(t), flows: bucket(t) })
					: undefined;
			const exportUp = (t: string) => split(t).export;
			const batUp = (t: string) => split(t).batteryCharge;
			const directUp = (t: string) => split(t).directUse;
			const gridCost = this.slotSum("grid", "cost");
			return [
				build(
					this.$t("energy.flow.directUse"),
					groupColor("pv"),
					directUp,
					() => 0,
					() => undefined,
					(t) => money(t)?.directUse
				),
				build(
					this.$t("energy.flow.batteryCharge"),
					groupColor("battery"),
					batUp,
					() => 0,
					() => undefined,
					(t) => money(t)?.batteryCharge
				),
				build(
					this.$t("energy.flow.batteryDischarge"),
					groupColor("battery"),
					() => 0,
					batOut,
					() => 0,
					(t) => pricedFlowCost(bucket(t), (f) => f.from === "battery")
				),
				build(
					this.$t("energy.flow.grid"),
					colors.grid || "",
					() => 0,
					gridIn,
					() => 0,
					gridCost
				),
				build(
					this.$t("energy.flow.export"),
					colors.export || "",
					exportUp,
					() => 0,
					(t) => money(t)?.export
				),
			];
		},
		stackLegends(): Legend[] {
			// the usage stack carries consumption as two series, one entity in the legend
			const entity = (s: HistorySeries) => s.paletteIndex ?? s.title;
			const total = (s: HistorySeries) =>
				this.stackSeries
					.filter((x) => entity(x) === entity(s))
					.flatMap((x) => x.data)
					.reduce((acc, slot) => acc + slot.energy + slot.returnEnergy, 0);
			const [direct, charge, discharge, gridImport, gridExport] = this.flowSeries;
			// both read top down like their stack
			const ordered =
				this.overview === OVERVIEW_VIEW.USAGE
					? this.overviewCurrency
						? this.usageSeries
						: [...this.usageSeries].reverse()
					: this.overviewCurrency
						? [gridImport, discharge, charge, direct, gridExport]
						: [gridExport, charge, direct, discharge, gridImport];
			return ordered
				.filter(
					(s, i): s is HistorySeries =>
						!!s && ordered.findIndex((x) => x && entity(x) === entity(s)) === i
				)
				.map((s) => ({
					label: s.title,
					color: s.color || "",
					value: this.overviewCurrency
						? this.fmtMoneyWithSymbol(
								currencySeriesValue(
									"meter",
									this.stackSeries
										.filter((x) => entity(x) === entity(s))
										.flatMap((x) => x.data),
									this.overviewCurrencySign
								),
								this.currency
							)
						: this.fmtKWh(total(s)),
				}));
		},
		batteries(): HistorySeries[] {
			return this.withData("battery");
		},
		// set up right now, whatever the period's data says
		hasPriceTariff(): boolean {
			return store.state.tariffGrid !== undefined;
		},
		hasCo2Tariff(): boolean {
			return store.state.tariffCo2 !== undefined;
		},
		// the overview compares own energy with the grid, without any there is nothing to tell
		hasSummary(): boolean {
			return this.batteries.length > 0 || this.pvSeries.length > 0;
		},
		meters(): HistorySeries[] {
			return this.withData("meter");
		},
		meterColors(): Record<string, string> {
			return this.entityColors(this.meters);
		},
		loadpoints(): HistorySeries[] {
			return this.withData("loadpoint");
		},
		flowChartFlows(): ChartFlow[] {
			const heatingTitles = this.loadpoints.filter((lp) => lp.isTemp).map((lp) => lp.title);
			if (!this.overviewCurrency) {
				return splitLoadpointFlows(this.flows, this.flow?.entities, heatingTitles);
			}
			const sums = new Map<string, Flow>();
			for (const bucket of this.flow?.buckets || []) {
				for (const f of bucket.flows) {
					const key = `${f.from}-${f.to}`;
					const sum = sums.get(key) ?? { from: f.from, to: f.to, energy: 0 };
					sum.energy += f.energy;
					if (f.cost != null) sum.cost = (sum.cost ?? 0) + f.cost;
					sums.set(key, sum);
				}
			}
			return splitLoadpointFlows([...sums.values()], this.flow?.entities, heatingTitles);
		},
		flowChartTotals(): Record<string, number> {
			const groups = this.loadpointGroups.map((g) => [`to-${g.key}`, this.total(g.entities)]);
			return {
				"from-pv": this.pvTotal,
				"from-battery": this.total(this.batteries, "returnEnergy"),
				"from-grid": this.gridImport,
				"to-home": this.homeEnergy,
				...Object.fromEntries(groups),
				"to-battery": this.total(this.batteries),
				"to-export": this.gridExport,
			};
		},
		loadpointColors(): Record<string, string> {
			return this.entityColors(this.loadpoints);
		},
		// chargers and heaters in a card each
		loadpointGroups(): {
			key: string;
			title: string;
			entities: HistorySeries[];
		}[] {
			return [
				{
					key: "charging",
					title: this.$t("energy.flow.charging"),
					entities: this.loadpoints.filter((lp) => !lp.isTemp),
				},
				{
					key: "heating",
					title: this.$t("energy.flow.heating"),
					entities: this.loadpoints.filter((lp) => lp.isTemp),
				},
			].filter((g) => g.entities.length > 0);
		},
		// finer buckets for the pattern chart, the day view has them already
		loadpointDaily(): HistorySeries[] {
			return this.patternSeries("loadpoint");
		},
		batteryDaily(): HistorySeries[] {
			return this.patternSeries("battery");
		},
		batteryDirection(): "charged" | "discharged" {
			return settings.energyBatteryDirection === "discharged" ? "discharged" : "charged";
		},
		batteryColors(): Record<string, string> {
			return Object.fromEntries(this.batteries.map((s, i) => [s.title, batteryColor(i)]));
		},
		consumptionTotal(): number {
			return this.homeEnergy + this.total(this.loadpoints);
		},
		// as a pattern over month or year: one direction of the grid, and the production
		gridDirection(): "import" | "export" {
			return settings.energyGridDirection === "export" ? "export" : "import";
		},
		gridDaily(): HistorySeries | null {
			const sum = this.dailySum("grid");
			if (!sum || this.gridDirection === "import") return sum;
			return {
				...sum,
				data: sum.data.map((slot) => ({
					...slot,
					energy: slot.returnEnergy,
					cost: slot.returnCost,
				})),
			};
		},
		// as high as the bars with their price panel, toggling must not move the page
		gridDailyHeight(): number {
			const prices = this.chartPrices;
			const panel = priceVaries(prices?.import) || priceVaries(prices?.feedin);
			return 200 + (panel ? PANEL_EXTRA : 0);
		},
		gridDailyColor(): string {
			return (this.gridDirection === "export" ? colors.export : colors.grid) || "";
		},
		pvDaily(): HistorySeries | null {
			return this.dailySum("pv", this.focusedPvSeries?.title);
		},
		pvSeries(): HistorySeries[] {
			return this.withData("pv");
		},
		forecastSeries(): HistorySeries[] {
			return this.series.filter((s) => s.group === "forecast");
		},
		hasForecast(): boolean {
			return this.forecastSeries.some((s) => s.data.some((slot) => slot.energy > 0));
		},
		pvTotal(): number {
			return this.total(this.pvSeries);
		},
		forecastTotal(): number {
			return this.total(this.forecastSeries);
		},
		autarky(): number {
			const consumption = this.sumFlows((f) => f.to === "home" || f.to === "loadpoint");
			return this.ratio(1 - this.sumFlows((f) => f.from === "grid") / consumption);
		},
		gridSeries(): HistorySeries[] {
			return this.withData("grid");
		},
		overviewCurrencySign(): 1 | -1 {
			return currencyChartSign("meter", this.stackSeries);
		},
		gridCurrencySign(): 1 | -1 {
			return currencyChartSign("grid", this.gridSeries);
		},
		// with the price overlay on, both prices as lines with their range over the period
		gridLegends(): Legend[] {
			// the calendar shows one direction: its entry stands out, both switch it
			const shown = this.gridDaily ? this.gridDirection : null;
			const pick = (direction: "import" | "export") =>
				shown ? { focusable: true, focusKey: direction, dim: shown !== direction } : {};
			const exportLegend: Legend = {
				label: this.$t("energy.grid.export"),
				color: colors.export || "",
				value: this.gridCurrency
					? this.fmtMoneyWithSymbol(
							this.gridDaily
								? (this.flow?.cost?.export ?? 0)
								: this.gridSeries.reduce(
										(acc, s) =>
											acc +
											currencyDirectionValue(
												"grid",
												"returnEnergy",
												s.data,
												this.gridCurrencySign
											),
										0
									),
							this.currency
						)
					: this.fmtKWh(this.gridExport),
				...pick("export"),
			};
			const importLegend: Legend = {
				label: this.$t("energy.grid.import"),
				color: colors.grid || "",
				value: this.gridCurrency
					? this.fmtMoneyWithSymbol(
							this.gridDaily
								? (this.flow?.cost?.import ?? 0)
								: this.gridSeries.reduce(
										(acc, s) =>
											acc +
											currencyDirectionValue(
												"grid",
												"energy",
												s.data,
												this.gridCurrencySign
											),
										0
									),
							this.currency
						)
					: this.fmtKWh(this.gridImport),
				...pick("import"),
			};
			// top of the stack first: energy export above import, currency import above export
			const list: Legend[] = this.gridCurrency
				? [importLegend, exportLegend]
				: [exportLegend, importLegend];
			const prices = this.gridPrices;
			const range = (band: PriceBand) => {
				const known = (v: (number | null)[]) => v.filter((x): x is number => x !== null);
				return this.fmtPriceRange(
					Math.min(...known(band.lo)),
					Math.max(...known(band.hi)),
					this.currency
				);
			};
			// a day shows the tariff's range, longer periods what was paid on average
			const cost = this.flow?.cost;
			const price = (band: PriceBand, amount?: number, energy?: number) =>
				this.isDay || !amount || !energy
					? range(band)
					: `ø ${this.fmtPricePerKWh(amount / energy, this.currency)}`;
			if (prices?.feedin) {
				list.push({
					label: this.$t("energy.grid.exportPrice"),
					color: colors.export || "",
					value: price(prices.feedin, cost?.export, cost?.exportEnergy),
					type: "line",
					dim: !!shown,
				});
			}
			if (prices?.import) {
				list.push({
					label: this.$t("energy.grid.importPrice"),
					color: colors.price || "",
					value: price(prices.import, cost?.import, cost?.importEnergy),
					type: "line",
					dim: !!shown,
				});
			}
			return list;
		},
		// per bucket for chart and tooltip: what the energy cost or earned, and its price.
		// A day's slots carry the tariff, longer buckets the effective price of their
		// energy, the tariff average where none flowed
		chartPrices(): PriceOverlay | null {
			const tariffs = this.gridPrices;
			if (!tariffs) return null;
			type Key = "cost" | "pricedEnergy" | "returnCost" | "pricedReturnEnergy";
			const sums = (key: Key) => {
				const out = Array.from({ length: this.bucketCount }, (): number | null => null);
				for (const s of this.gridSeries) {
					for (const slot of s.data) {
						const v = slot[key];
						if (v == null) continue;
						const i = this.bucketIndex(slot.start);
						out[i] = (out[i] ?? 0) + v;
					}
				}
				return out;
			};
			const band = (tariff: PriceBand | undefined, costKey: Key, energyKey: Key) => {
				if (!tariff) return undefined;
				const cost = sums(costKey);
				if (this.effectivePeriod === PERIODS.DAY) return { ...tariff, cost };
				const energy = sums(energyKey);
				// by priced energy, not all energy: unpriced slots must not dilute it
				const avg = tariff.avg.map((price, i) =>
					energy[i] ? cost[i]! / energy[i]! : price
				);
				return { avg, lo: avg, hi: avg, cost };
			};
			return {
				import: band(tariffs.import, "cost", "pricedEnergy"),
				feedin: band(tariffs.feedin, "returnCost", "pricedReturnEnergy"),
			};
		},
		// the tariff per bucket, its average and range
		gridPrices(): PriceOverlay | null {
			if (!this.tariffs.length) return null;
			const band = (key: "grid" | "feedin"): PriceBand | undefined => {
				const empty = () =>
					Array.from({ length: this.bucketCount }, (): number | null => null);
				const out = { avg: empty(), lo: empty(), hi: empty() };
				for (const t of this.tariffs) {
					const v = t[key];
					if (v === undefined) continue;
					const i = this.bucketIndex(t.start);
					out.avg[i] = v;
					out.lo[i] = t[`${key}Min`] ?? v;
					out.hi[i] = t[`${key}Max`] ?? v;
				}
				return out.avg.some((v) => v !== null) ? out : undefined;
			};
			return { import: band("grid"), feedin: band("feedin") };
		},
		gridImport(): number {
			return this.gridSeries.reduce((acc, s) => acc + sumEnergy(s), 0);
		},
		gridExport(): number {
			return this.total(this.gridSeries, "returnEnergy");
		},
		// no grid meter rows in the period, the cards would only show zeros
		hasGrid(): boolean {
			return this.series.some(
				(s) =>
					s.group === "grid" &&
					s.data.some((slot) => slot.energy > 0 || slot.returnEnergy > 0)
			);
		},
		// per bucket the forecast and what was produced
		forecastDeviation(): ([number, number] | null)[] | null {
			if (!this.hasForecast) return null;
			const pv = this.buckets("pv", "energy");
			// a bucket without a persisted forecast slot (restart gap) has no delta to show
			const known = new Set(
				this.forecastSeries.flatMap((s) =>
					s.data.map((slot) => this.bucketIndex(slot.start))
				)
			);
			return this.buckets("forecast", "energy").map((f, i): [number, number] | null =>
				known.has(i) ? [f, pv[i] || 0] : null
			);
		},
		bucketCount(): number {
			switch (this.effectivePeriod) {
				case PERIODS.DAY:
					// 92 or 100 on a day with a daylight saving change
					return Math.round((this.to.getTime() - this.from.getTime()) / SLOT_MS);
				case PERIODS.MONTH:
					return daysInMonth(this.shown.year, this.shown.month);
				default:
					return 12;
			}
		},
		selfConsumption(): number {
			return (
				1 - this.sumFlows((f) => f.to === "export") / this.sumFlows((f) => f.from === "pv")
			);
		},
		// today's day view is still running, show what the forecast still expects
		inFlightDay(): boolean {
			return this.effectivePeriod === PERIODS.DAY && this.isToday(this.from);
		},
		solar(): UiSolarDetails | undefined {
			const solar = store.uiForecast.value.solar;
			return store.state.solarAdjusted ? adjustedSolar(solar) : solar;
		},
		// forecast energies are Wh
		remainingForecast(): number | undefined {
			const today = this.solar?.today;
			return today ? today.energy / 1e3 : undefined;
		},
		// production split into what was used and what went to the grid
		selfShare(): number {
			return this.ratio(this.selfConsumption);
		},
		// a system picked in the legend, the card then shows it alone
		// a single production entity has nothing to focus
		pickPv(): ((s: HistorySeries) => void) | undefined {
			return this.pvSeries.length > 1 ? this.toggleFocusPvSeries : undefined;
		},
		focusedPvSeries(): HistorySeries | undefined {
			return this.focusedPv === null ? undefined : this.pvSeries[this.focusedPv];
		},
		// the picked or only system is the title, the group a crumb before it
		productionTitle(): string {
			const only = this.pvSeries.length === 1 ? this.pvSeries[0] : undefined;
			return (this.focusedPvSeries ?? only)?.title || this.$t("energy.production.title");
		},
		productionParent(): string {
			const title = this.$t("energy.production.title");
			return this.productionTitle === title ? "" : title;
		},
		// the forecast tile switches the gap view, underlined while it is on. Not a
		// button without a forecast or in the pattern
		forecastSelected(): string | undefined {
			if (!this.forecastPickable) return undefined;
			return this.forecastGap ? this.forecastStatKey : "";
		},
		// the pattern has no forecast to compare with
		forecastPickable(): boolean {
			const pattern = !this.isDay && this.entityChart === ENTITY_CHART.PATTERN;
			return this.hasForecast && !pattern;
		},
		showForecastGap(): boolean {
			return this.forecastGap && this.forecastPickable;
		},
		forecastStatKey(): string {
			return this.productionStats.find((s) => s.selectable !== false)?.key ?? "";
		},
		productionStats(): StatItem[] {
			// a picked system counts alone, shares and forecast are known for the site only
			const focused = this.focusedPvSeries;
			const produced = focused ? sumEnergy(focused) : this.pvTotal;
			const producedCost = focused
				? focused.data.reduce((acc, slot) => acc + (slot.cost ?? 0), 0)
				: this.pvSeries.reduce(
						(acc, s) => acc + s.data.reduce((sum, slot) => sum + (slot.cost ?? 0), 0),
						0
					);
			const moneyFirst =
				this.currencyMode &&
				this.pvSeries.some((s) => s.data.some((slot) => slot.cost != null));
			const list: StatItem[] = [
				{
					key: "energy",
					label: this.$t("energy.production.produced"),
					number: moneyFirst ? producedCost : produced,
					format: moneyFirst
						? (v: number) => this.fmtMoneyWithSymbol(v, this.currency)
						: (v: number) => this.fmtKWh(v),
					sub: moneyFirst ? this.fmtKWh(produced) : "",
					selectable: false,
				},
				{
					key: "selfConsumed",
					label: this.$t("energy.production.selfConsumed"),
					number: this.selfShare,
					format: (v: number) => this.fmtPercentage(v),
					selectable: false,
				},
			];
			if (this.inFlightDay && this.remainingForecast !== undefined) {
				// own key: a fresh number animation
				list.push({
					key: "remaining",
					label: this.$t("energy.group.forecast"),
					number: this.remainingForecast,
					format: (v: number) => this.fmtKWh(v),
					sub: this.$t("energy.production.remainingToday"),
				});
			} else if (this.forecastTotal > 0) {
				// absolute error per bucket, so misses in both directions do not cancel out
				const deviation = this.forecastDeviation || [];
				const error = deviation.reduce(
					(acc, s) => acc + (s ? Math.abs(s[0] - s[1]) : 0),
					0
				);
				// overlap of both curves relative to their union, so too much and too little weigh the same
				const produced = deviation.reduce((acc, s) => acc + (s ? s[1] : 0), 0);
				const total = this.forecastTotal + produced;
				list.push({
					key: "forecast",
					label: this.$t("energy.group.forecast"),
					number: this.ratio((total - error) / (total + error)),
					format: (v: number) => this.fmtPercentage(v),
					sub: this.$t("energy.production.accuracy"),
				});
			}
			return list;
		},
		// entities only when there is more than one, forecast as a line entry
		productionLegends(): Legend[] {
			const n = this.pvSeries.length;
			const list: Legend[] =
				n > 1
					? this.pvSeries.map((s, i) => ({
							label: s.title,
							color: darken(groupColor("pv"), stepAlpha(i, n)),
							value: this.currencyMode
								? this.fmtMoneyWithSymbol(
										s.data.reduce((acc, slot) => acc + (slot.cost ?? 0), 0),
										this.currency
									)
								: this.fmtKWh(this.total([s])),
							focusable: true,
							focusKey: i,
							dim:
								this.showForecastGap ||
								(this.focusedPv !== null && this.focusedPv !== i),
						}))
					: [];
			if (this.hasForecast) {
				list.push({
					label: this.$t("energy.group.forecast"),
					color: groupColor("forecast"),
					value: this.fmtKWh(this.forecastTotal),
					type: "line",
					focusable: this.forecastPickable,
					focusKey: "forecast",
					dim: this.focusedPv !== null,
				});
			}
			if (this.showForecastGap) {
				list.push({
					label: this.$t("energy.production.deviation"),
					color: groupColor("forecast"),
					value: "",
					type: "hatched",
				});
			}
			return list;
		},
		entityChart(): ENTITY_CHART {
			const stored = settings.energyEntityChart as ENTITY_CHART;
			return Object.values(ENTITY_CHART).includes(stored) ? stored : ENTITY_CHART.BARS;
		},
		showValueMode(): boolean {
			return !!this.flow?.cost;
		},
		valueMode(): VALUE_MODE {
			if (!this.showValueMode) return VALUE_MODE.ENERGY;
			return settings.energyValueMode === VALUE_MODE.CURRENCY
				? VALUE_MODE.CURRENCY
				: VALUE_MODE.ENERGY;
		},
		currencyMode(): boolean {
			return this.valueMode === VALUE_MODE.CURRENCY;
		},
		gridCurrency(): boolean {
			return this.currencyMode;
		},
		overviewCurrency(): boolean {
			return this.currencyMode;
		},
		// month buckets are days already, year and total need the extra daily fetch
		// the day view already has 15 minute buckets
		consumerDaily(): HistorySeries | null {
			if (this.effectivePeriod === PERIODS.DAY) return this.consumerSeries;
			return this.entitySeries(this.dailySeries);
		},
		// the pattern chart needs finer buckets than the period view for the open
		// consumer and every loadpoint, production, grid and batteries
		dailyKey(): string {
			const pattern =
				this.entityChart === ENTITY_CHART.PATTERN && this.effectivePeriod !== PERIODS.DAY;
			const titles = [this.activeConsumer, ...this.loadpoints.map((s) => s.title)].filter(
				Boolean
			);
			return pattern ? `${this.shownKey}|${titles.join(",")}` : "";
		},
		// csv of the period's series, same query as the charts
		downloadHref(): string {
			const params = new URLSearchParams({
				lang: this.$i18n?.locale,
				from: this.from.toISOString(),
				to: this.to.toISOString(),
				aggregate: this.aggregate,
			});
			return `./api/history/energy?${params.toString()}`;
		},
		aggregate(): string {
			return aggregateOf(this.effectivePeriod);
		},
		others(): number {
			return (
				this.othersOf(this.series)?.data.reduce((acc, slot) => acc + slot.energy, 0) || 0
			);
		},

		// what the route asks for: the header and the next request
		requested(): Span {
			return resolveSpan(this.period, this.year, this.month, this.day);
		},
		effectivePeriod(): PERIODS {
			return this.shown.period;
		},
		periodOptions() {
			return ENERGY_PERIODS.map((value) => ({
				name: this.$t(`sessions.period.${value}`),
				value,
			}));
		},
		showDayNavigation(): boolean {
			return this.requested.period === PERIODS.DAY;
		},
		showMonthNavigation(): boolean {
			return this.requested.period === PERIODS.MONTH;
		},
		showYearNavigation(): boolean {
			return [PERIODS.MONTH, PERIODS.YEAR].includes(this.requested.period);
		},
		from(): Date {
			return this.shown.from;
		},
		to(): Date {
			return this.shown.to;
		},
		fetchKey(): string {
			return `${this.requested.from.getTime()}|${this.requested.to.getTime()}`;
		},
		shownKey(): string {
			return `${this.from.getTime()}|${this.to.getTime()}`;
		},
	},
	watch: {
		homeSourcesDetail: "refreshSources",
		// runs before the page re-renders for the new period: the place to note what
		// the user is looking at
		fetchKey() {
			this.holdScroll();
			this.fetchData();
		},
		dailyKey() {
			this.fetchDaily();
		},
		offline(offline) {
			if (!offline) this.fetchData();
		},
		historyUpdated() {
			this.fetchData();
		},
	},
	mounted() {
		this.fetchData();
		this.fetchDaily();
		// holdScroll keeps the position, the browser's own anchoring works against it
		document.documentElement.style.overflowAnchor = "none";
	},
	beforeUnmount() {
		document.documentElement.style.overflowAnchor = "";
		this.holdStop?.();
	},
	methods: {
		groupColor,
		// one value per slot, day or month spanning the whole period, so a running day
		// stays empty on the right
		buckets(group: string, key: "energy" | "returnEnergy"): number[] {
			const out = Array.from({ length: this.bucketCount }, () => 0);
			for (const s of this.series.filter((s) => s.group === group)) {
				for (const slot of s.data) {
					const i = this.bucketIndex(slot.start);
					out[i] = (out[i] || 0) + slot[key];
				}
			}
			return out;
		},
		bucketIndex(start: string): number {
			const t = new Date(start).getTime();
			// elapsed slots like the chart's categories, wall clock times repeat or skip
			if (this.effectivePeriod === PERIODS.DAY) {
				return Math.floor((t - this.from.getTime()) / SLOT_MS);
			}
			const { month, day } = dateParts(t);
			return this.effectivePeriod === PERIODS.MONTH ? day - 1 : month;
		},
		total(list: HistorySeries[], key: "energy" | "returnEnergy" = "energy"): number {
			return list.reduce((acc, s) => acc + sumEnergy(s, key), 0);
		},
		// entities of a group that metered anything in the period
		withData(group: string): HistorySeries[] {
			return this.series.filter(
				(s) =>
					s.group === group &&
					s.data.some((slot) => slot.energy > 0 || slot.returnEnergy > 0)
			);
		},
		// energy per bucket summed over the entities of a group
		slotSum(group: string, key: "energy" | "returnEnergy" | "cost"): (start: string) => number {
			const out = new Map<string, number>();
			for (const s of this.series.filter((s) => s.group === group)) {
				for (const slot of s.data)
					out.set(slot.start, (out.get(slot.start) || 0) + (slot[key] ?? 0));
			}
			return (start) => out.get(start) || 0;
		},
		entityColors(list: HistorySeries[]): Record<string, string> {
			const titles = list.map((s) => s.title).sort();
			return resolveColors(titles, this.deviceColors);
		},
		sumFlows(match: (f: Flow) => boolean): number {
			return this.flows.filter(match).reduce((acc, f) => acc + f.energy, 0);
		},
		ratio(v: number): number {
			return Number.isFinite(v) ? Math.min(100, Math.max(0, v * 100)) : 0;
		},
		clearFocusPv() {
			this.focusedPv = null;
		},
		toggleForecastGap() {
			this.forecastGap = !this.forecastGap;
			this.focusedPv = null;
		},
		// a system or the forecast, one at a time
		toggleFocusPv(legend: Legend) {
			if (legend.focusKey === undefined) return;
			if (legend.focusKey === "forecast") return this.toggleForecastGap();
			this.focusPv(legend.focusKey as number);
		},
		toggleFocusPvSeries(s: HistorySeries) {
			this.focusPv(this.pvSeries.indexOf(s));
		},
		// a second pick of the focused entity shows all again
		focusPv(key: number) {
			this.focusedPv = this.focusedPv === key ? null : key;
			this.forecastGap = false;
		},
		async fetchData() {
			this.loading = true;
			const requestKey = this.fetchKey;
			const span = this.requested;
			try {
				const [flow, energy, tariffs] = await Promise.all([
					this.fetchFlow(span.from, span.to, span.period),
					this.fetchEnergy(span.from, span.to, span.period),
					this.fetchTariffs(span.from, span.to, span.period),
				]);
				// a newer request superseded this one
				if (requestKey !== this.fetchKey) return;
				this.shown = span;
				this.flow = flow.data || null;
				this.series = attachCosts(energy.data || [], this.flow?.buckets);
				this.tariffs = tariffs.data || [];
				if (this.focusedPv !== null && this.focusedPv >= this.pvSeries.length)
					this.focusedPv = null;
				this.prefetchAdjacent();
			} catch (e) {
				console.error("Failed to load energy flow", e);
				// another period failed: its header must not sit above the previous data
				if (requestKey === this.fetchKey && requestKey !== this.shownKey) {
					this.shown = span;
					this.flow = null;
					this.series = [];
					this.tariffs = [];
				}
			} finally {
				if (requestKey === this.fetchKey) {
					this.loading = false;
					// the new content settles: charts take their height, numbers run in
					this.holdUntil = performance.now() + 700;
				}
			}
		},
		fetchFlow(from: Date, to: Date, period: PERIODS, aggregate = aggregateOf(period)) {
			return api.get("history/flow", {
				params: {
					from: from.toISOString(),
					to: to.toISOString(),
					aggregate,
				},
			});
		},
		fetchTariffs(from: Date, to: Date, period: PERIODS) {
			return api.get("history/tariffs", {
				params: {
					from: from.toISOString(),
					to: to.toISOString(),
					aggregate: aggregateOf(period),
				},
			});
		},
		fetchEnergy(from: Date, to: Date, period: PERIODS) {
			return api.get("history/energy", {
				params: {
					from: from.toISOString(),
					to: to.toISOString(),
					aggregate: aggregateOf(period),
				},
			});
		},
		// home minus all consumers per bucket, clamped so meter noise never goes negative
		othersOf(series: HistorySeries[]): HistorySeries | null {
			const home = series.find((s) => s.group === "home");
			if (!home) return null;
			const tracked = new Map<string, number>();
			for (const s of series.filter((s) => s.group === "consumer")) {
				for (const slot of s.data)
					tracked.set(slot.start, (tracked.get(slot.start) || 0) + slot.energy);
			}
			const buckets = series === this.dailySeries ? this.patternBuckets : this.flow?.buckets;
			return {
				title: this.$t("energy.consumers.others"),
				group: "consumer",
				virtual: true,
				data: home.data.map((slot) => ({
					...slot,
					energy: Math.max(0, slot.energy - (tracked.get(slot.start) || 0)),
					cost: othersCost(buckets, slot.start),
				})),
			};
		},
		entitySeries(series: HistorySeries[]): HistorySeries | null {
			if (!this.activeConsumer) return null;
			if (this.activeConsumer === OTHERS) return this.othersOf(series);
			return (
				series.find((s) => s.group === "consumer" && s.title === this.activeConsumer) ||
				null
			);
		},
		focusGridLegend(legend: Legend) {
			this.setGridDirection(legend.focusKey as string);
		},
		setBatteryDirection(direction: string) {
			settings.energyBatteryDirection = direction;
		},
		// a group's finer buckets for the pattern chart, the day view has them already
		patternSeries(group: string): HistorySeries[] {
			const list = this.isDay ? this.series : this.dailySeries;
			return list.filter((s) => s.group === group);
		},
		setGridDirection(direction: string) {
			settings.energyGridDirection = direction;
		},
		setEntityChart(chart: ENTITY_CHART) {
			settings.energyEntityChart = chart;
		},
		setValueMode(mode: VALUE_MODE) {
			settings.energyValueMode = mode;
		},
		// one group's finer buckets as a single series, null unless the pattern shows them
		dailySum(group: string, title?: string): HistorySeries | null {
			if (this.isDay || this.entityChart !== ENTITY_CHART.PATTERN) return null;
			const list = this.dailySeries.filter(
				(s) => s.group === group && (!title || s.title === title)
			);
			if (!list.length) return null;
			return { ...list[0]!, data: sumSeries(list) };
		},
		async fetchDaily() {
			if (!this.dailyKey) {
				this.dailySeries = [];
				this.patternBuckets = [];
				return;
			}
			const requestKey = this.dailyKey;
			const base = {
				from: this.from.toISOString(),
				to: this.to.toISOString(),
				// hours for a month, days for year and total
				aggregate: this.effectivePeriod === PERIODS.MONTH ? "hour" : "day",
			};
			// the consumer itself, others needs home and all consumers, plus the loadpoints
			const scopes: Record<string, string>[] = [];
			if (this.activeConsumer === OTHERS)
				scopes.push({ group: "home" }, { group: "consumer" });
			else if (this.activeConsumer) scopes.push({ title: this.activeConsumer });
			if (this.loadpoints.length) scopes.push({ group: "loadpoint" });
			scopes.push({ group: "pv" });
			if (this.batteries.length) scopes.push({ group: "battery" });
			if (this.hasGrid) scopes.push({ group: "grid" });
			try {
				const res = await Promise.all(
					scopes.map((scope) =>
						api.get("history/energy", { params: { ...base, ...scope } })
					)
				);
				let buckets = [];
				try {
					const flow = await this.fetchFlow(
						this.from,
						this.to,
						this.effectivePeriod,
						this.effectivePeriod === PERIODS.MONTH ? "hour" : "day"
					);
					buckets = flow.data?.buckets || [];
				} catch (e) {
					console.error("Failed to load daily flow", e);
				}
				if (requestKey !== this.dailyKey) return;
				this.patternBuckets = buckets;
				this.dailySeries = attachCosts(
					res.flatMap((r) => r.data || []),
					this.patternBuckets
				);
			} catch (e) {
				console.error("Failed to load daily energy", e);
			}
		},
		// Switching the period changes the page in several steps: controls and cards
		// re-render for the new period at once, the data follows, charts and numbers
		// settle after that. The card the user is looking at stays where it is through
		// all of them, until the content has settled or the user scrolls
		holdScroll() {
			const anchors = this.scrollAnchors();
			if (!anchors.length) return;
			// a switch during a running hold starts over from where the page is now
			this.holdStop?.();
			// open until the data is in, fetchData sets the end
			this.holdUntil = Infinity;
			const restore = () => {
				// a card can be gone in the new period, the next one takes over
				const anchor = anchors.find((a) => a.el().isConnected);
				if (!anchor) return;
				const delta = anchor.el().getBoundingClientRect().top - anchor.top;
				if (Math.abs(delta) > 1) window.scrollBy({ top: delta, behavior: "instant" });
			};
			let frame = 0;
			const stop = () => {
				cancelAnimationFrame(frame);
				this.holdStop = null;
			};
			// every frame, before it is painted
			const tick = () => {
				if (performance.now() > this.holdUntil) return stop();
				restore();
				frame = requestAnimationFrame(tick);
			};
			frame = requestAnimationFrame(tick);
			this.holdStop = stop;
			// the user takes over. Capture phase: the chart touch gate stops propagation
			for (const event of ["wheel", "touchstart", "keydown"]) {
				window.addEventListener(event, stop, { once: true, passive: true, capture: true });
			}
		},
		// the card under the sticky header first, then the ones below it. A card that
		// reaches above the header counts: its chart is what the user sees
		scrollAnchors(): { el: () => Element; top: number }[] {
			const header = (this.$refs["header"] as { $el?: Element } | undefined)?.$el;
			const line = header?.getBoundingClientRect().bottom ?? 0;
			const cards = [...document.querySelectorAll("[data-anchor]")].map((el) => ({
				// a named card can be replaced by its counterpart for the new period
				el: () => {
					const name = el.getAttribute("data-anchor");
					if (el.isConnected || !name) return el;
					return document.querySelector(`[data-anchor="${name}"]`) ?? el;
				},
				top: el.getBoundingClientRect().top,
				bottom: el.getBoundingClientRect().bottom,
			}));
			// a card that only shows its last rows is not what the user looks at
			const first = cards.findIndex((c) => c.bottom > line + 100);
			return first < 0 ? cards.slice(-1) : cards.slice(first);
		},
		setGroupChart(chart: GROUP_CHART) {
			settings.energyGroupChart = chart;
		},
		selectConsumerSeries(s: HistorySeries) {
			this.selectConsumer(s.virtual ? OTHERS : s.title);
		},
		selectConsumerLegend(legend: Legend) {
			this.selectConsumer(legend.focusKey as string);
		},
		// a second click on the open entity closes it, like the production legend
		selectConsumer(key: string | null) {
			const next = key === this.consumer ? null : key;
			const query = this.buildBaseQuery();
			if (next) query["consumer"] = next;
			else delete query["consumer"];
			this.$router.push({ query });
		},
		// the consumer's priced energy at its slot costs, undefined without priced slots
		consumerCost(title: string): number | undefined {
			return pricedSinkCost(entityFlows(this.flow?.entities, "consumer", title), "home")
				?.cost;
		},
		showHomeSources() {
			this.showSources(this.homeSourcesDetail);
		},
		// an open breakdown follows the period: the card it came from sends its new numbers
		refreshSources(detail: SourcesDetail) {
			if (detail.owner === this.sourcesDetail.owner) this.sourcesDetail = detail;
		},
		showSources(detail: SourcesDetail) {
			this.sourcesDetail = detail;
			(this.$refs["sourcesModal"] as unknown as { open: () => void }).open();
		},
		// a bar in the year view opens that month, a day bar opens that day
		drillDown(start: Date) {
			if (this.effectivePeriod === PERIODS.DAY) return;
			const query = this.buildBaseQuery();
			const { year, month, day } = dateParts(start);
			query["year"] = String(year);
			query["month"] = String(month + 1);
			if (this.effectivePeriod === PERIODS.MONTH) {
				query["day"] = String(day);
				delete query["period"];
			} else {
				query["period"] = PERIODS.MONTH;
				delete query["day"];
			}
			this.$router.push({ query });
		},
		// warm the browser http cache for the prev/next period
		prefetchAdjacent() {
			for (const offset of [-1, 1]) {
				const from = shiftPeriod(this.effectivePeriod, this.from, offset);
				const to = shiftPeriod(this.effectivePeriod, this.from, offset + 1);
				if (from > new Date() || to <= this.startDate) continue;
				this.fetchFlow(from, to, this.effectivePeriod).catch(() => {});
				this.fetchEnergy(from, to, this.effectivePeriod).catch(() => {});
				this.fetchTariffs(from, to, this.effectivePeriod).catch(() => {});
			}
		},
		buildBaseQuery(): Record<string, string | undefined> {
			const out: Record<string, string | undefined> = {};
			for (const [k, v] of Object.entries(this.$route.query)) {
				if (typeof v === "string") out[k] = v;
			}
			return out;
		},
		changePeriod(newPeriod: PERIODS) {
			const query = this.buildBaseQuery();
			query["period"] = newPeriod === PERIODS.DAY ? undefined : newPeriod;
			if (newPeriod === PERIODS.DAY) {
				query["year"] = String(this.requested.year);
				query["month"] = String(this.requested.month);
				query["day"] = String(this.day ?? dateParts(new Date()).day);
			} else if (newPeriod === PERIODS.MONTH) {
				query["year"] = String(this.requested.year);
				query["month"] = String(this.requested.month);
				delete query["day"];
			} else {
				query["year"] = String(this.requested.year);
				delete query["month"];
				delete query["day"];
			}
			this.$router.push({ query });
		},
		showCurrent() {
			const now = dateParts(new Date());
			const { period } = this.requested;
			this.updateDate({
				year: now.year,
				month: period === PERIODS.YEAR ? undefined : now.month + 1,
				day: period === PERIODS.DAY ? now.day : undefined,
			});
		},
		updateDate({ year, month, day }: { year: number; month?: number; day?: number }) {
			const query = this.buildBaseQuery();
			query["year"] = String(year);
			if (month !== undefined) query["month"] = String(month);
			else delete query["month"];
			if (day !== undefined) query["day"] = String(day);
			else if (this.requested.period !== PERIODS.DAY) delete query["day"];
			this.$router.push({ query });
		},
	},
});
</script>

<style scoped>
@import "../../css/breakpoints.css";

/* overlay: the sizer sets the height, the chart fills it */
.fill-stack {
	display: grid;
}
.fill-stack > * {
	grid-area: 1 / 1;
	min-width: 0;
}
</style>
