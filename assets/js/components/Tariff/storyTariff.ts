const SLOT = 15 * 60 * 1000;

// two days of rates between min and max, peaking in the morning and evening
export function tariff(min: number, max: number) {
  const from = new Date().setMinutes(0, 0, 0);
  return Array.from({ length: 48 * 4 }, (_, i) => {
    const start = from + i * SLOT;
    const date = new Date(start);
    const hour = date.getHours() + date.getMinutes() / 60;
    const shape =
      0.2 + 0.4 * Math.exp(-(((hour - 8) / 2) ** 2)) + 0.8 * Math.exp(-(((hour - 19) / 1.5) ** 2));
    return { start, end: start + SLOT, value: min + (max - min) * shape };
  });
}
