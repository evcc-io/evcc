import { defineComponent, type PropType } from "vue";
import formatter from "@/mixins/formatter";
import echartsChart from "@/mixins/echartsChart";
import { PERIODS, type Session } from "./types";
import { fromParts, dateParts } from "@/utils/time";

// chartOption is provided by each consuming component's computed
type WithChartOption = { chartOption: Record<string, unknown> };

// shared date bucketing and axis formatting for the history bar charts
export default defineComponent({
  mixins: [formatter, echartsChart],
  props: {
    sessions: { type: Array as PropType<Session[]>, default: () => [] },
    period: { type: String as PropType<PERIODS>, default: PERIODS.TOTAL },
  },
  computed: {
    firstDay(): Date | null {
      if (this.sessions.length === 0) {
        return null;
      }
      return new Date(this.sessions[0]!.created);
    },
    lastDay(): Date | null {
      if (this.sessions.length === 0) {
        return null;
      }
      return new Date(this.sessions[this.sessions.length - 1]!.created);
    },
    month(): number {
      return this.firstDay ? dateParts(this.firstDay).month + 1 : 1;
    },
    year(): number {
      return this.firstDay ? dateParts(this.firstDay).year : 0;
    },
    hasSessions(): boolean {
      return this.sessions.length > 0;
    },
    // bucket index range [from, to] for the selected period. A year has its months
    // without any session, the other periods take their range from the sessions
    bucketRange(): [number, number] | null {
      if (this.period === PERIODS.YEAR) {
        return [1, 12];
      }
      if (!this.firstDay || !this.lastDay) return null;
      if (this.period === PERIODS.TOTAL) {
        return [dateParts(this.firstDay).year, dateParts(this.lastDay).year];
      }
      const { year, month } = dateParts(this.lastDay);
      // days of the month, calendar math is zone free
      return [1, new Date(Date.UTC(year, month + 1, 0)).getUTCDate()];
    },
    tooltipHead(): (label: string) => string {
      if (this.period === PERIODS.TOTAL) {
        return (label) => label;
      }
      if (this.period === PERIODS.YEAR) {
        return (label) => this.fmtMonthByIndex(Number(label) - 1, "long");
      }
      return (label) => this.fmtDayMonth(fromParts(this.year, this.month - 1, Number(label)));
    },
  },
  methods: {
    bucketIndex(date: Date): number {
      const { year, month, day } = dateParts(date);
      if (this.period === PERIODS.MONTH) return day;
      if (this.period === PERIODS.YEAR) return month + 1;
      return year;
    },
    xAxisLabel(label: string): string {
      return this.period === PERIODS.YEAR
        ? this.fmtMonthByIndex(Number(label) - 1, "short")
        : label;
    },
    applyChartOption() {
      this.chart?.setOption((this as unknown as WithChartOption).chartOption, {
        notMerge: true,
      });
    },
  },
});
