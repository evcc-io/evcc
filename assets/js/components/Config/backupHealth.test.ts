import { describe, expect, test } from "vite-plus/test";
import { backupHealth } from "./backupHealth";
import type { BackupConfig, BackupStatus } from "@/types/evcc";

const HOUR = 60 * 60 * 1000;
const now = new Date("2026-11-22T12:00:00Z").getTime();
const ago = (ms: number) => new Date(now - ms).toISOString();

const daily = {
  schedule: "daily",
  time: "03:00",
  keep: 3,
  path: "/mnt/usb",
} as BackupConfig;
const weekly = { ...daily, schedule: "weekly" } as BackupConfig;

describe("backupHealth", () => {
  const cases: [string, BackupConfig, BackupStatus, string][] = [
    ["running wins", daily, { running: true, lastError: "x" }, "running"],
    ["failed", daily, { running: false, lastError: "x", lastSuccess: ago(HOUR) }, "failed"],
    ["never", daily, { running: false }, "never"],
    ["ok", daily, { running: false, lastSuccess: ago(20 * HOUR) }, "ok"],
    ["daily within grace", daily, { running: false, lastSuccess: ago(24.5 * HOUR) }, "ok"],
    ["daily overdue", daily, { running: false, lastSuccess: ago(26 * HOUR) }, "overdue"],
    ["weekly ok after 3 days", weekly, { running: false, lastSuccess: ago(72 * HOUR) }, "ok"],
    ["weekly overdue", weekly, { running: false, lastSuccess: ago(8 * 24 * HOUR) }, "overdue"],
  ];

  test.each(cases)("%s", (_, config, status, expected) => {
    expect(backupHealth(config, status, now)).toBe(expected);
  });
});
