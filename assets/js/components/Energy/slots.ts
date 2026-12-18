import { SLOT_MS } from "@/utils/time";

// average power in W of a slot's energy in kWh
export const slotWatts = (kWh: number) => (kWh * 1000 * 36e5) / SLOT_MS;
