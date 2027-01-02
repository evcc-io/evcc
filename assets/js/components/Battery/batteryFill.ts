export type FillLevels = {
  fill: number; // 0..1 of the inner battery height
  grid: number; // 0..1, stacked from the bottom
  pv: number; // 0..1, stacked above the grid share
  mix: boolean;
};

const clamp = (value: number, min: number, max: number) => Math.min(max, Math.max(min, value));

// Fill height follows SoC. With a stored pvShare the fill splits into grid at the
// bottom and solar above it. Without pvShare the whole fill stays one block.
export const fillLevels = (soc: number, pvShare?: number): FillLevels => {
  const fill = clamp(Number.isFinite(soc) ? soc : 0, 0, 100) / 100;
  if (typeof pvShare !== "number" || !Number.isFinite(pvShare)) {
    return { fill, grid: 0, pv: fill, mix: false };
  }
  const share = clamp(pvShare, 0, 1);
  return { fill, grid: fill * (1 - share), pv: fill * share, mix: true };
};
