import { SWIPE_MS } from "./swipe";

export interface SlotRange {
  first: number;
  last: number;
}

export const containsSlot = (range: SlotRange | null, index: number) =>
  !!range && index >= range.first && index <= range.last;

// Listen outside the plot as well, so a drag can reach the first and last slots.
export function attachSlotSelection(
  el: HTMLElement,
  slotAt: (x: number, y: number, dragging: boolean) => number | undefined,
  select: (range: SlotRange) => void
) {
  let cancel = () => {};

  const start = (event: PointerEvent) => {
    cancel();
    if (!event.isPrimary || event.button !== 0) return;
    const rect = el.getBoundingClientRect();
    const first = slotAt(event.clientX - rect.left, event.clientY - rect.top, false);
    if (first === undefined) return;

    const controller = new AbortController();
    const options = { capture: true, signal: controller.signal };
    let last = first;
    const update = (index: number) => {
      last = index;
      select({ first: Math.min(first, index), last: Math.max(first, index) });
    };

    // A quick horizontal swipe belongs to the date navigator.
    const touch = event.pointerType === "touch";
    let ready = !touch;
    const timer = touch
      ? setTimeout(() => {
          ready = true;
          update(first);
        }, SWIPE_MS)
      : undefined;

    cancel = () => {
      clearTimeout(timer);
      controller.abort();
    };
    const move = (e: PointerEvent) => {
      if (e.pointerId !== event.pointerId) return;
      const dx = Math.abs(e.clientX - event.clientX);
      if (!ready) {
        if (dx > 8 || Math.abs(e.clientY - event.clientY) > 8) cancel();
        return;
      }
      if (first === last && dx < 3) return;
      const index = slotAt(e.clientX - rect.left, e.clientY - rect.top, true);
      if (index !== undefined && index !== last) update(index);
    };
    if (touch) {
      el.addEventListener(
        "touchmove",
        (e) => {
          if (ready && e.cancelable) e.preventDefault();
        },
        { ...options, passive: false }
      );
    }
    window.addEventListener("pointermove", move, options);
    window.addEventListener("pointerup", cancel, options);
    window.addEventListener("pointercancel", cancel, options);
    window.addEventListener("blur", cancel, options);
    window.addEventListener(
      "keydown",
      (e) => {
        if (e.key === "Escape") cancel();
      },
      options
    );
  };

  el.addEventListener("pointerdown", start, true);
  return () => {
    cancel();
    el.removeEventListener("pointerdown", start, true);
  };
}
