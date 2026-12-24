import { SWIPE_MS } from "./swipe";

export interface SlotRange {
  first: number;
  last: number;
}

export const containsSlot = (range: SlotRange | null, index: number) =>
  !!range && index >= range.first && index <= range.last;

export function startSlotSelection(
  event: PointerEvent,
  slotAt: (x: number, y: number, dragging: boolean) => number | undefined,
  previous: SlotRange | null,
  select: (range: SlotRange | null) => void
) {
  const el = event.currentTarget;
  if (!(el instanceof HTMLElement) || !event.isPrimary || event.button !== 0) return;
  const rect = el.getBoundingClientRect();
  const first = slotAt(event.clientX - rect.left, event.clientY - rect.top, false);
  if (first === undefined) return;

  const controller = new AbortController();
  const { signal } = controller;
  const options = { capture: true, signal };
  let last = first;
  let changed = false;
  const update = (index: number) => {
    changed = true;
    last = index;
    select({ first: Math.min(first, index), last: Math.max(first, index) });
  };
  const cancel = () => {
    controller.abort();
    if (changed) select(previous);
  };

  // A quick horizontal swipe belongs to the date navigator.
  let ready = event.pointerType !== "touch";
  if (!ready) {
    const timer = setTimeout(() => {
      ready = true;
      if (!previous) update(first);
    }, SWIPE_MS);
    signal.addEventListener("abort", () => clearTimeout(timer), { once: true });
    el.addEventListener(
      "touchmove",
      (e) => {
        if (ready && e.cancelable) e.preventDefault();
      },
      { ...options, passive: false }
    );
  }
  const move = (e: PointerEvent) => {
    if (e.pointerId !== event.pointerId) return;
    const dx = Math.abs(e.clientX - event.clientX);
    if (!ready) {
      if (dx > 8 || Math.abs(e.clientY - event.clientY) > 8) controller.abort();
      return;
    }
    if (first === last && dx < 3) return;
    const index = slotAt(e.clientX - rect.left, e.clientY - rect.top, true);
    if (index !== undefined && index !== last) update(index);
  };
  const release = (e: PointerEvent) => {
    if (e.pointerId !== event.pointerId) return;
    // Holding still reads the tooltip. Only a drag commits a range.
    if (last === first) cancel();
    else controller.abort();
  };

  // Listen outside the plot as well, so a drag can reach the first and last slots.
  // A second pointer interrupts the drag, even when it lands on another chart.
  window.addEventListener("pointerdown", cancel, options);
  window.addEventListener("pointermove", move, options);
  window.addEventListener("pointerup", release, options);
  window.addEventListener("pointercancel", cancel, options);
  window.addEventListener("blur", cancel, { signal });
  window.addEventListener(
    "keydown",
    (e) => {
      if (e.key === "Escape") controller.abort();
    },
    options
  );
  return controller;
}
