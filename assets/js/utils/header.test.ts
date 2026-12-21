import { describe, expect, test } from "vite-plus/test";
import { encodeHeaderValue } from "./header";

describe("encodeHeaderValue", () => {
  test("keeps ascii", () => {
    expect(encodeHeaderValue("secret 123!")).toBe("secret 123!");
  });

  test("encodes non-ascii", () => {
    expect(encodeHeaderValue("pässwört€1")).toBe("=?UTF-8?B?cMOkc3N3w7ZydOKCrDE=?=");
  });

  test("encodes values the server would decode", () => {
    expect(encodeHeaderValue("=?UTF-8?B?YQ==?=")).toBe("=?UTF-8?B?PT9VVEYtOD9CP1lRPT0/PQ==?=");
  });
});
