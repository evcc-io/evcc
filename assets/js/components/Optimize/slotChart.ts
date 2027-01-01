import { defineComponent, type PropType } from "vue";
import echartsChart from "@/mixins/echartsChart";
import type { EvoptData } from "./TimeSeriesDataTable.vue";
import { slotParents, slotTimes, splitSlots } from "./chart";

// charts stacked over the same slots and plot width share their tooltip position: the
// hovered chart reports the pointer's x, the others show their tooltip there
export default defineComponent({
  mixins: [echartsChart],
  props: {
    evopt: { type: Object as PropType<EvoptData>, required: true },
    timestamp: { type: String, default: "" },
    hoverX: { type: Number as PropType<number | null>, default: null },
  },
  emits: ["hover"],
  data() {
    return { hovered: false };
  },
  computed: {
    // request slots beyond 48h may be clock hours, the charts show them as quarters
    parents(): number[] {
      return slotParents(this.evopt.req.time_series.dt);
    },
    dt(): number[] {
      return splitSlots(this.evopt.req.time_series.dt, this.parents);
    },
    times(): number[] {
      return slotTimes(this.timestamp, this.dt);
    },
  },
  watch: {
    hoverX(x: number | null) {
      // the hovered chart shows its own tooltip
      if (this.hovered || !this.chart) return;
      if (x === null) {
        this.chart.dispatchAction({ type: "hideTip" });
      } else {
        this.chart.dispatchAction({ type: "showTip", x, y: this.chart.getHeight() / 2 });
      }
    },
  },
  methods: {
    onChartInit() {
      const zr = this.chart?.getZr();
      zr?.on("mousemove", (e) => {
        this.hovered = true;
        this.$emit("hover", e.offsetX);
      });
      zr?.on("globalout", () => {
        this.hovered = false;
        this.$emit("hover", null);
      });
    },
  },
});
