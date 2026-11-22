import { describe, expect, test } from "vite-plus/test";
import { backupError } from "./backupErrors";

const t = (key: string) => `t:${key}`;

describe("backupError", () => {
  test("known code is explained, technical message kept as detail", () => {
    expect(backupError(t, "permission denied", "accessDenied")).toEqual({
      message: "t:config.backup.error.accessDenied",
      detail: "permission denied",
    });
  });
  test("unknown code shows the message as is", () => {
    expect(backupError(t, "something", "other")).toEqual({ message: "something" });
    expect(backupError(t, "something")).toEqual({ message: "something" });
    expect(backupError(t)).toEqual({ message: "" });
  });
});
