/** Error codes classified by the backend, see backup.ErrorCode. */
const CODES = ["config", "accessDenied", "notFound"] as const;

export type BackupErrorCode = (typeof CODES)[number];

/** Explained backup error, the technical message is kept as detail. */
export interface BackupError {
  message: string;
  detail?: string;
}

/** Translates a classified backup error, unknown errors are shown as they are. */
export function backupError(
  t: (key: string) => string,
  error?: string,
  code?: string
): BackupError {
  if (code && (CODES as readonly string[]).includes(code)) {
    return { message: t(`config.backup.error.${code}`), detail: error };
  }
  return { message: error || "" };
}
