import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { validateState } from "../scripts/state-schema/validate";
import { ChildProcess } from "child_process";

test.use({ baseURL: baseUrl() });

let instance: ChildProcess | undefined;

test.beforeAll(async () => {
  instance = await start(undefined, undefined, ["--demo"]);
});
test.afterAll(async () => {
  // force quit by instance, shutdown endpoint disabled
  await stop(instance);
});

test("/api/state matches the openapi State schema", async ({ request }) => {
  // loadpoint values appear over the first update cycles, poll until stable
  await expect
    .poll(
      async () => {
        const res = await request.get("/api/state");
        const { errors, undocumented } = validateState(await res.json());
        return [...errors, ...undocumented];
      },
      { timeout: 30000 }
    )
    .toEqual([]);
});
