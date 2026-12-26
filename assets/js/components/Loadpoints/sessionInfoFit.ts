/**
 * Decides how many session stats can be shown as fixed columns next to each
 * other. The stats that do not fit stay reachable through the dropdown.
 *
 * Rules:
 * - If every stat fits, all of them are shown and the dropdown disappears.
 * - Otherwise the dropdown takes one cell on the right. It reserves the width
 *   of the widest stat it may have to show, so picking another stat never
 *   changes the number of columns.
 * - Narrow cards (or an unmeasurable layout) fall back to 0 fixed columns,
 *   which is the classic single-stat-plus-dropdown layout.
 *
 * @param widths    natural width of each stat in priority order (px)
 * @param available width of the container the stats are laid out in (px)
 * @param gap       space between two neighbouring cells (px)
 * @returns number of leading stats that are shown as fixed columns
 */
export function fitColumns(widths: number[], available: number, gap: number): number {
  const count = widths.length;
  if (count === 0 || !(available > 0)) return 0;

  // space taken by the first `k` columns including the gaps between them
  const used = (k: number) =>
    widths.slice(0, k).reduce((sum, width) => sum + width, 0) + gap * Math.max(0, k - 1);

  // everything fits: no dropdown needed
  if (used(count) <= available) return count;

  // keep as many fixed columns as possible while leaving room for the dropdown.
  // k starts at count - 1: a dropdown with a single entry would be as wide as
  // that entry's own column, so it can never fit when the full row did not.
  for (let k = count - 1; k > 0; k--) {
    const dropdown = Math.max(...widths.slice(k));
    if (used(k) + gap + dropdown <= available) return k;
  }
  return 0;
}
