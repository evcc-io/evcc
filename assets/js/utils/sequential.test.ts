import { describe, expect, test } from "vite-plus/test";
import sequential from "./sequential";
import sleep from "./sleep";

describe("sequential", () => {
  test("starts a request after the previous one finished", async () => {
    const enqueue = sequential();
    const log: string[] = [];
    const request = (name: string, ms: number) => async () => {
      log.push(`${name} start`);
      await sleep(ms);
      log.push(`${name} end`);
    };
    await Promise.all([enqueue(request("a", 20)), enqueue(request("b", 0))]);
    expect(log).toEqual(["a start", "a end", "b start", "b end"]);
  });

  test("continues after a failed request", async () => {
    const enqueue = sequential();
    const failed = enqueue(() => Promise.reject(new Error("failed")));
    const next = enqueue(() => Promise.resolve("ok"));
    await expect(failed).rejects.toThrow("failed");
    expect(await next).toBe("ok");
  });
});
