import { echarts, forecastGrid } from "../Forecast/echarts";
import { weekStart } from "@/units";
import { dateParts } from "@/utils/time";
import { SankeyChart, HeatmapChart } from "echarts/charts";
import { CalendarComponent, VisualMapComponent } from "echarts/components";

echarts.use([SankeyChart, HeatmapChart, CalendarComponent, VisualMapComponent]);

export * from "../Forecast/echarts";

// same insets on every energy plot so they line up across cards, wide enough for the
// value axis on the right and the panel axis or side labels on the left. Fixed: echarts
// would otherwise shrink each grid on its own to fit its labels
export function energyGrid() {
  // room for the descenders of month names below the axis
  return { ...forecastGrid(), left: 36, right: 36, bottom: 20, outerBoundsMode: "none" };
}

// boundary axis positions between the last day of a week and the first of the next
export function weekBoundaries(from: Date, days: number, country?: string): number[] {
  const start = weekStart(country);
  const { year, month } = dateParts(from);
  // weekday of a calendar date, the same in every zone
  const weekday = (day: number) => new Date(Date.UTC(year, month, day)).getUTCDay();
  return Array.from({ length: days - 1 }, (_, i) => i + 1)
    .filter((i) => weekday(i + 1) === start)
    .map((i) => i - 0.5);
}
