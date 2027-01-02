import { defineComponent } from "vue";

export type Breakpoint = "xs" | "sm" | "md" | "lg" | "xl" | "xxl";

// bootstrap breakpoints, value = last width still inside
export const MAX_WIDTH: Record<Breakpoint, number> = {
  xs: 575,
  sm: 767,
  md: 991,
  lg: 1199,
  xl: 1399,
  xxl: Infinity,
};

const BREAKPOINTS = Object.entries(MAX_WIDTH) as [Breakpoint, number][];

export function isMobileWidth(width: number = window.innerWidth): boolean {
  return width <= MAX_WIDTH.sm;
}

function currentBreakpoint(): Breakpoint {
  const width: number = window.innerWidth;
  return BREAKPOINTS.find(([, maxWidth]) => width <= maxWidth)![0];
}

export default defineComponent({
  data() {
    return {
      // real value from the start: a later switch remounts the mobile layout
      breakpoint: currentBreakpoint(),
    };
  },
  methods: {
    updateBreakpoint(): void {
      this.breakpoint = currentBreakpoint();
    },
  },
  mounted() {
    this.updateBreakpoint();
    window.addEventListener("resize", this.updateBreakpoint);
  },
  beforeUnmount() {
    window.removeEventListener("resize", this.updateBreakpoint);
  },
});
