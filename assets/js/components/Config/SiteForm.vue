<template>
	<form :id="`${idPrefix}Form`" class="container mx-0 px-0" @submit.prevent="save">
		<p v-if="error" class="text-danger">{{ error }}</p>
		<component
			:is="row"
			:id="`${idPrefix}Title`"
			:label="$t('config.site.siteTitle.label')"
			:help="help('siteTitle')"
		>
			<input :id="`${idPrefix}Title`" v-model="title" class="form-control" />
		</component>

		<component
			:is="row"
			:id="`${idPrefix}Location`"
			:label="$t('config.site.location.label')"
			:help="locationHelp"
			:error="locationError"
		>
			<Combobox
				:id="`${idPrefix}Location`"
				v-model="locationText"
				:options="places"
				:placeholder="$t('config.site.location.placeholder')"
				:invalid="!!locationError"
				:loading="searching"
				remote
			>
				<template #footer>{{ attribution }}</template>
			</Combobox>
			<div v-if="compact && locationError" class="text-danger small mt-1">
				{{ locationError }}
			</div>
			<div
				v-if="location"
				class="mt-2 d-flex flex-column gap-2 small"
				data-testid="site-location"
			>
				<div v-if="isPlace">{{ coordinates }}</div>
				<LocationMap
					v-if="mapVisible"
					:lat="location.lat"
					:lon="location.lon"
					:label="$t('config.site.location.map')"
				/>
				<div>
					{{ radiusHint }}
					<button
						v-if="!mapVisible"
						type="button"
						class="btn btn-link btn-sm text-primary p-0 border-0 align-baseline"
						@click="showMap"
					>
						{{ $t("config.site.location.showMap") }}
					</button>
				</div>
			</div>
		</component>

		<component
			:is="row"
			:id="`${idPrefix}Country`"
			:label="$t('config.site.country.label')"
			:help="help('country')"
		>
			<select
				:id="`${idPrefix}Country`"
				v-model="country"
				class="form-select"
				@change="onCountryChange"
			>
				<option value="">---</option>
				<template v-if="browserCountry">
					<option :value="browserCountry.code">{{ browserCountry.name }}</option>
					<option disabled>─────</option>
				</template>
				<option v-for="c in countries" :key="c.code" :value="c.code">
					{{ c.name }}
				</option>
			</select>
		</component>

		<component
			:is="row"
			:id="`${idPrefix}Timezone`"
			:label="$t('config.site.timezone.label')"
			:help="help('timezone')"
			:warning="timezoneWarning"
		>
			<Combobox
				:id="`${idPrefix}Timezone`"
				v-model="timezone"
				:options="timezoneOptions"
				:placeholder="timezonePlaceholder"
				:invalid="timezoneInvalid"
				@update:model-value="timezonePrefilled = false"
			/>
		</component>

		<component
			:is="row"
			:id="`${idPrefix}Currency`"
			:label="$t('config.site.currency.label')"
			:help="help('currency')"
			:example="currencyExample"
		>
			<select :id="`${idPrefix}Currency`" v-model="currency" class="form-select" required>
				<option v-for="c in currencies" :key="c.code" :value="c.code">
					{{ c.code }} - {{ c.name }}
				</option>
			</select>
			<div v-if="compact" class="form-text evcc-gray">{{ currencyExample }}</div>
		</component>

		<PropertyCollapsible v-if="!compact">
			<template #advanced>
				<FormRow
					:id="`${idPrefix}GridConnection`"
					:label="$t('config.site.gridConnection.label')"
					:help="gridConnectionHelp"
				>
					<select
						:id="`${idPrefix}GridConnection`"
						v-model="gridConnection"
						class="form-select"
					>
						<option
							v-for="option in gridConnectionOptions"
							:key="option.value"
							:value="option.value"
						>
							{{ option.name }}
						</option>
					</select>
				</FormRow>
			</template>
		</PropertyCollapsible>

		<slot :saving="saving" :changed="changed" />
	</form>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import FormRow from "./FormRow.vue";
import CompactFormRow from "../Helper/FormRow.vue";
import PropertyCollapsible from "./PropertyCollapsible.vue";
import Combobox from "../Helper/Combobox.vue";
import LocationMap from "./LocationMap.vue";
import store from "@/store";
import api from "@/api";
import { COUNTRIES, CURRENCY, GRID_CONNECTION, type ServiceOption } from "@/types/evcc";
import formatter from "@/mixins/formatter";
import { browserTimeZone, isTimeZone, timeZoneMissing, utcOffset } from "@/utils/time";
import {
	formatLocation,
	parseLocation,
	searchPlaces,
	OSM_ATTRIBUTION,
	SEARCH_PROVIDER,
	SITE_RADIUS,
	type Location,
	type Place,
} from "@/utils/location";

const SEARCH_DELAY = 300;

// IANA names the browser lists, without UTC and under the names it prefers (Asia/Calcutta
// for Asia/Kolkata). Older browsers have no list, a typed name is still checked.
const TIME_ZONES: string[] = [...new Set(["UTC", ...(Intl.supportedValuesOf?.("timeZone") ?? [])])];

// time zones of a country, not available in every browser
function countryTimeZones(country: string): string[] {
	if (!country) return [];
	try {
		const locale = new Intl.Locale(`und-${country}`) as Intl.Locale & {
			getTimeZones?: () => string[];
			timeZones?: string[];
		};
		return locale.getTimeZones?.() ?? locale.timeZones ?? [];
	} catch {
		return [];
	}
}

// country of the browser language, older browsers have no Intl.Locale
function browserRegion(): string | undefined {
	try {
		return new Intl.Locale(navigator.language).maximize().region;
	} catch {
		return undefined;
	}
}

export default defineComponent({
	name: "SiteForm",
	components: { FormRow, CompactFormRow, PropertyCollapsible, Combobox, LocationMap },
	mixins: [formatter],
	props: {
		// without help texts and advanced settings
		compact: Boolean,
		// dom ids, the form is rendered in the site modal and in the setup wizard
		idPrefix: { type: String, default: "site" },
		// time zone in use and the saved one, IANA names. The field itself is "timezone"
		activeTimezone: String,
		timezoneConfigured: String,
	},
	emits: ["saved"],
	data() {
		return {
			attribution: OSM_ATTRIBUTION,
			saving: false,
			error: "",
			title: "",
			currency: CURRENCY.EUR,
			country: "",
			// IANA name, empty follows the system
			timezone: "",
			// follows the country, also while it has no safe guess
			timezonePrefilled: false,
			gridConnection: GRID_CONNECTION.THREE_PHASE_FOUR_WIRE,
			// coordinates or an address to search for
			locationText: "",
			locationError: "",
			places: [] as Place[],
			// search result the text was taken from
			place: null as Place | null,
			searching: false,
			searchTimer: undefined as ReturnType<typeof setTimeout> | undefined,
			searchAbort: null as AbortController | null,
			mapVisible: false,
			initial: {
				title: "",
				currency: CURRENCY.EUR as string,
				country: "",
				timezone: "",
				gridConnection: GRID_CONNECTION.THREE_PHASE_FOUR_WIRE,
				location: "",
			},
		};
	},
	computed: {
		// the wizard uses the label-left row without help texts
		row() {
			return this.compact ? "CompactFormRow" : "FormRow";
		},
		currencies() {
			return Object.values(CURRENCY).map((code) => ({
				code,
				name: this.fmtCurrencyName(code),
			}));
		},
		countries() {
			return COUNTRIES.map((code) => ({ code, name: this.fmtCountryName(code) })).sort(
				(a, b) => a.name.localeCompare(b.name, this.$i18n.locale)
			);
		},
		browserCountry() {
			const region = browserRegion();
			return this.countries.find((c) => c.code === region);
		},
		timezoneOptions(): ServiceOption[] {
			const ofCountry = countryTimeZones(this.country);
			// the city without underscores, so "new york" finds America/New_York
			const city = (value: string) => value.split("/").pop()!.replace(/_/g, " ");
			// a saved name may be one the browser does not list
			const saved = this.initial.timezone;
			const zones =
				!saved || TIME_ZONES.includes(saved) ? TIME_ZONES : [saved, ...TIME_ZONES];
			return zones.map((value) => ({
				value,
				label: [city(value), this.fmtTimeZoneName(value)].filter(Boolean).join(", "),
				hint: utcOffset(value),
				match: ofCountry.includes(value),
			}));
		},
		timezonePlaceholder(): string {
			// with a saved time zone the one in use is not the system's
			const timezone = this.timezoneConfigured ? "" : this.activeTimezone;
			return timezone
				? this.$t("config.site.timezone.system", { timezone })
				: this.$t("config.site.timezone.systemUnknown");
		},
		// until one is picked, the onboarding picks the browser's
		timezoneWarning(): string | undefined {
			const missing = timeZoneMissing(this.timezoneConfigured, this.activeTimezone);
			return missing && !this.timezone && !this.compact
				? this.$t("config.site.timezone.warning")
				: undefined;
		},
		timezoneChanged() {
			return this.timezone !== this.initial.timezone;
		},
		timezoneInvalid(): boolean {
			return this.timezoneChanged && !!this.timezone && !isTimeZone(this.timezone);
		},
		titleChanged() {
			return this.title !== this.initial.title;
		},
		currencyChanged() {
			return this.currency !== this.initial.currency;
		},
		countryChanged() {
			return this.country !== this.initial.country;
		},
		voltage() {
			return store.state?.voltage ?? 230;
		},
		lineVoltage() {
			return Math.round((this.voltage * Math.sqrt(3)) / 10) * 10;
		},
		gridConnectionOptions() {
			const { voltage, lineVoltage } = this;
			return [
				{
					value: GRID_CONNECTION.THREE_PHASE_FOUR_WIRE,
					name: this.$t("config.site.gridConnection.3p4w", { voltage, lineVoltage }),
				},
				{
					value: GRID_CONNECTION.THREE_PHASE_THREE_WIRE,
					name: this.$t("config.site.gridConnection.3p3w", { voltage }),
				},
			];
		},
		gridConnectionChanged() {
			return this.gridConnection !== this.initial.gridConnection;
		},
		gridConnectionHelp() {
			const { voltage, lineVoltage } = this;
			return this.$t(`config.site.gridConnection.description.${this.gridConnection}`, {
				voltage,
				lineVoltage,
			});
		},
		location(): Location | null {
			const typed = parseLocation(this.locationText);
			if (typed) return typed;
			return this.place?.value === this.locationText ? this.place.location : null;
		},
		// an address, the coordinates are shown below
		isPlace(): boolean {
			return !!this.location && !parseLocation(this.locationText);
		},
		coordinates(): string {
			return this.location ? formatLocation(this.location) : "";
		},
		// text that is neither coordinates nor a picked search result
		locationUnresolved(): boolean {
			return !!this.locationText.trim() && !this.location;
		},
		locationChanged(): boolean {
			return this.locationUnresolved || this.coordinates !== this.initial.location;
		},
		locationHelp(): string | undefined {
			if (this.compact) return undefined;
			return this.$t("config.site.location.description", { provider: SEARCH_PROVIDER });
		},
		radiusHint(): string {
			const distance = this.fmtNumber(SITE_RADIUS, 0, "meter");
			return this.$t("config.site.location.radius", { distance });
		},
		changed() {
			return (
				this.locationChanged ||
				this.titleChanged ||
				this.currencyChanged ||
				this.countryChanged ||
				this.timezoneChanged ||
				this.gridConnectionChanged
			);
		},
		currencyExample() {
			const price = this.fmtPricePerKWh(0.122, this.currency);
			const amount = this.fmtMoney(20.2, this.currency, true, true);
			const key = this.compact
				? "onboarding.site.currencyHint"
				: "config.site.currency.example";
			return this.$t(key, { price, amount });
		},
	},
	watch: {
		locationText(text: string) {
			this.locationError = "";
			this.cancelSearch();
			if (this.pick(text)) return;
			// coordinates are never sent, they contain no letters
			if (text.trim().length < 3 || !/\p{L}/u.test(text)) {
				this.places = [];
				return;
			}
			this.searching = true;
			this.searchTimer = setTimeout(() => this.search(text), SEARCH_DELAY);
		},
	},
	mounted() {
		// the site modal loads when it opens, a hidden one must not ask for the login
		if (this.compact) this.load();
	},
	unmounted() {
		this.cancelSearch();
	},
	methods: {
		help(key: string): string | undefined {
			return this.compact ? undefined : this.$t(`config.site.${key}.description`);
		},
		load() {
			this.saving = false;
			this.error = "";
			this.title = store.state?.siteTitle || "";
			this.currency = store.state?.currency || CURRENCY.EUR;
			this.country = store.state?.country || "";
			this.timezone = this.timezoneConfigured || "";
			this.timezonePrefilled = false;
			this.gridConnection =
				store.state?.gridConnection ?? GRID_CONNECTION.THREE_PHASE_FOUR_WIRE;
			this.initial = {
				title: this.title,
				currency: this.currency,
				country: this.country,
				gridConnection: this.gridConnection,
				timezone: this.timezone,
				location: "",
			};
			this.cancelSearch();
			this.locationText = "";
			this.places = [];
			this.place = null;
			this.mapVisible = false;
			if (this.compact) {
				if (!this.title) this.title = this.$t("onboarding.site.defaultTitle");
				if (!this.country) this.country = this.browserCountry?.code || "";
				if (!this.timezone) this.timezone = browserTimeZone() || "";
			}
			this.loadLocation();
		},
		async loadLocation() {
			const { data } = await api.get("/config/location");
			this.locationText = data ? formatLocation(data) : "";
			this.initial.location = this.locationText;
		},
		cancelSearch() {
			clearTimeout(this.searchTimer);
			this.searchAbort?.abort();
			this.searching = false;
		},
		async search(text: string) {
			const abort = new AbortController();
			this.searchAbort = abort;
			try {
				this.places = await searchPlaces(text, this.$i18n.locale, abort.signal);
				// typed out in full, nothing left to choose
				this.pick(text);
			} catch (e) {
				if (abort.signal.aborted) return;
				this.places = [];
				this.locationError = (e as Error).message;
			}
			this.searching = false;
		},
		pick(text: string): boolean {
			const place = this.places.find((p) => p.value === text);
			if (!place) return false;
			// the search has contacted the map provider's network already
			this.place = place;
			this.mapVisible = true;
			this.prefill(place);
			return true;
		},
		showMap() {
			this.mapVisible = true;
		},
		// country of the place and its time zone, a time zone already chosen stays
		prefill({ country }: Place) {
			if (!country || !COUNTRIES.includes(country)) return;
			this.country = country;
			this.prefillTimezone();
		},
		onCountryChange() {
			if (this.timezonePrefilled) this.prefillTimezone();
		},
		prefillTimezone() {
			if (this.timezone && !this.timezonePrefilled) return;
			// countries with several time zones: only the one of the browser is a safe guess
			const zones = countryTimeZones(this.country);
			const browser = browserTimeZone();
			const single = zones.length === 1 ? zones[0]! : "";
			this.timezone = browser && zones.includes(browser) ? browser : single;
			this.timezonePrefilled = true;
		},
		async save() {
			if (this.timezoneInvalid) {
				this.error = this.$t("config.site.timezone.invalid");
				return;
			}
			if (this.locationUnresolved) {
				this.locationError = this.$t("config.site.location.unresolved");
				return;
			}
			this.saving = true;
			this.error = "";
			try {
				const requests = [];
				if (this.titleChanged) {
					requests.push(api.put("/config/site", { title: this.title }));
				}
				if (this.timezoneChanged) {
					requests.push(api.put("/config/timezone", JSON.stringify(this.timezone)));
				}
				if (this.currencyChanged) {
					requests.push(api.put("/config/currency", JSON.stringify(this.currency)));
				}
				if (this.countryChanged) {
					requests.push(api.put("/config/country", JSON.stringify(this.country)));
				}
				if (this.gridConnectionChanged) {
					requests.push(
						api.put("/config/gridconnection", JSON.stringify(this.gridConnection))
					);
				}
				if (this.locationChanged) {
					requests.push(api.put("/config/location", JSON.stringify(this.location)));
				}
				await Promise.all(requests);
				this.$emit("saved");
			} catch (e) {
				this.error = (e as Error).message;
			}
			this.saving = false;
		},
	},
});
</script>

<style scoped>
.container {
	margin-left: calc(var(--bs-gutter-x) * -0.5);
	margin-right: calc(var(--bs-gutter-x) * -0.5);
	padding-right: 0;
}
</style>
