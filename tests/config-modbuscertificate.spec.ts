import fs from "fs";
import { parse } from "yaml";
import { test, expect } from "@playwright/test";
import { start, stop, baseUrl, restart } from "./evcc";
import { expectModalHidden, expectModalVisible } from "./utils";

test.use({ baseURL: baseUrl() });

test.afterEach(async () => {
  await stop();
});

const { certificate } = parse(fs.readFileSync("tests/config-eebus.evcc.yaml", "utf8")).eebus;

test("modbus certificate: reject invalid, upload, remove", async ({ page }) => {
  await start();
  await page.goto("/#/config");

  const card = page.getByTestId("modbuscertificate");
  const modal = page.getByTestId("modbuscertificate-modal");
  const edit = card.getByRole("button", { name: "edit" });

  await expect(card).toContainText(["Configured", "no"].join(""));

  // upload is validated
  await edit.click();
  await expectModalVisible(modal);
  await expect(modal.getByRole("button", { name: "Remove" })).toHaveCount(0);
  await modal.getByLabel("Public certificate").fill("public");
  await modal.getByLabel("Private key").fill("private");
  await modal.getByRole("button", { name: "Save" }).click();
  await expect(modal.getByText("failed to find any PEM data")).toBeVisible();

  await modal.getByLabel("Public certificate").fill(certificate.public);
  await modal.getByLabel("Private key").fill(certificate.private);
  await modal.getByRole("button", { name: "Save" }).click();
  await expectModalHidden(modal);
  await expect(card).toContainText(["Configured", "yes"].join(""));

  await restart();
  await page.reload();

  await edit.click();
  await expectModalVisible(modal);
  await expect(modal.getByLabel("Public certificate")).toHaveValue(/BEGIN CERTIFICATE/);
  await expect(modal.getByLabel("Private key")).toHaveValue("***");

  page.on("dialog", async (dialog) => await dialog.accept());
  await modal.getByRole("button", { name: "Remove" }).click();
  await expectModalHidden(modal);
  await expect(card).toContainText(["Configured", "no"].join(""));
});
