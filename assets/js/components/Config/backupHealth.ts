import type { BackupConfig, BackupStatus } from "@/types/evcc";

/** Overall state of the automatic backup. */
export type BackupHealth = "running" | "failed" | "overdue" | "never" | "ok";

const HOUR = 60 * 60 * 1000;
const DAY = 24 * HOUR;

/** Time after which the last successful backup counts as overdue, matches the backend catch-up. */
export function backupOverdueAfter(config?: BackupConfig): number {
  const period = config?.schedule === "weekly" ? 7 * DAY : DAY;
  return period + HOUR;
}

/** Summarizes the backup status into a single state. */
export function backupHealth(
  config: BackupConfig | undefined,
  status: BackupStatus | undefined,
  now = Date.now()
): BackupHealth {
  if (status?.running) return "running";
  // errors are cleared by the next successful backup
  if (status?.lastError) return "failed";
  if (!status?.lastSuccess) return "never";
  if (now - new Date(status.lastSuccess).getTime() > backupOverdueAfter(config)) return "overdue";
  return "ok";
}
