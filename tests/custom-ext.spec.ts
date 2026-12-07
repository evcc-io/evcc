import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { openMoreMenu } from "./utils";

test.use({ baseURL: baseUrl() });

let server: Server;

test.beforeAll(async () => {
  server = createServer((req, res) => {
    res.setHeader("Content-Type", "text/html; charset=utf-8");
    res.end(`<h1>Setup ${req.url} ${req.headers["x-forwarded-prefix"]}</h1>`);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address() as AddressInfo;

  await start("basics.evcc.yaml", null, [
    "--disable-auth",
    "--custom-ext-url",
    `http://127.0.0.1:${port}`,
    "--custom-ext-title",
    "Setup",
  ]);
});

test.afterAll(async () => {
  await stop();
  server.closeAllConnections();
  await new Promise<void>((resolve) => server.close(() => resolve()));
});

test("more menu opens proxied service", async ({ page }) => {
  await page.goto("/");
  const menu = await openMoreMenu(page);
  await menu.getByRole("link", { name: "Setup" }).click();

  await expect(page).toHaveURL(/\/ext\/custom\/$/);
  await expect(page.getByRole("heading")).toHaveText("Setup / /ext/custom");
});
