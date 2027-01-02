export type FillLevels = {
  fill: number;
  grid: number;
  pv: number;
  mix: boolean;
};

const clamp = (value: number, min: number, max: number) => Math.min(max, Math.max(min, value));

export const fillLevels = (soc: number, pvShare?: number): FillLevels => {
  const fill = clamp(Number.isFinite(soc) ? soc : 0, 0, 100) / 100;
  if (typeof pvShare !== "number" || !Number.isFinite(pvShare)) {
    return { fill, grid: 0, pv: fill, mix: false };
  }
  const share = clamp(pvShare, 0, 1);
  return { fill, grid: fill * (1 - share), pv: fill * share, mix: true };
};
