// Shared view-model types for the experimental battery page.

import type { BatteryForecast, BatterySuggestion } from "@/types/evcc";

export interface SocPoint {
  t: number; // epoch ms
  soc: number; // 0..100
}

export interface BatterySeries {
  id: string;
  title: string;
  capacity: number; // kWh
  currentSoc: number; // 0..100
  history: SocPoint[]; // ascending t, <= now
  forecast: SocPoint[]; // ascending t, >= now (may be empty)
}

export interface BatteryStatusCardModel {
  id?: number;
  title: string;
  soc: number;
  power: number;
  capacity: number;
  color: string;
  controllable: boolean;
  suggestion: BatterySuggestion | null;
  forecast: BatteryForecast | null;
  price?: number; // per kWh of the stored energy, site-wide
  co2?: number; // g/kWh of the stored energy, site-wide
}

export interface BatteryHistorySlot {
  start: string;
  socTemp?: number | null;
}
export interface BatteryHistorySeries {
  title?: string;
  group: string;
  data: BatteryHistorySlot[];
}
