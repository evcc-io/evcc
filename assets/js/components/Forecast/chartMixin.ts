import { defineComponent } from "vue";
import echartsChart from "@/mixins/echartsChart";
import "./chartStyles.css";

export default defineComponent({
  mixins: [echartsChart],
  props: {
    chartWidth: { type: Number, required: true },
    startDate: { type: Date, required: true },
    endDate: { type: Date, required: true },
    scrollLeft: { type: Number, default: 0 },
  },
  emits: ["scroll"],
  data() {
    return { tooltipVisible: false };
  },
  watch: {
    scrollLeft(val: number) {
      const el = this.$refs["scrollEl"] as HTMLElement;
      if (el && Math.abs(el.scrollLeft - val) > 1) {
        el.scrollLeft = val;
      }
    },
  },
  methods: {
    onScroll(e: Event) {
      this.$emit("scroll", (e.target as HTMLElement).scrollLeft);
    },
    onChartInit() {
      this.chart?.on("showTip", () => {
        this.tooltipVisible = true;
      });
      this.chart?.on("hideTip", () => {
        this.tooltipVisible = false;
      });
    },
    onTouchTooltipReset() {
      this.tooltipVisible = false;
    },
  },
});
