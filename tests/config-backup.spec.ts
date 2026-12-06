import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { test, expect } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import { expectModalHidden, expectModalVisible } from "./utils";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

let backupDir: string;

test.beforeEach(async ({ page }) => {
  backupDir = fs.mkdtempSync(path.join(os.tmpdir(), "evcc-backup-test-"));
  await start();
  await page.goto("/#/config");
});

test.afterEach(async () => {
  await stop();
  fs.rmSync(backupDir, { recursive: true, force: true });
});

test.describe("automatic backup", async () => {
  test("not configured", async ({ page }) => {
    await expect(page.getByTestId("backup")).toBeVisible();
    await expect(page.getByTestId("backup")).toContainText(["Configured", "no"].join(""));
  });

  test("failed backup is shown and explained", async ({ page }) => {
    // valid settings, but evcc is not allowed to write to the folder
    const readonly = path.join(backupDir, "readonly");
    fs.mkdirSync(readonly, { mode: 0o555 });

    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-modal");
    await expectModalVisible(modal);
    await modal.getByLabel("Folder").fill(readonly);
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);
    await restart();

    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await modal.getByTestId("backup-run").click();
    await expect(modal.getByTestId("backup-last-error")).toContainText("Access denied");
    await expect(modal.getByTestId("backup-last-error")).toContainText("permission denied");
    await expect(modal.getByText("Access denied")).toHaveCount(1);

    await modal.getByRole("button", { name: "Cancel" }).click();
    await expectModalHidden(modal);
    await expect(page.getByTestId("backup").getByTestId("device-tag-lastBackup")).toContainText(
      "failed"
    );
  });

  test("missing folder is not created", async ({ page }) => {
    // e.g. a USB stick that is not mounted
    const missing = path.join(backupDir, "usb");

    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-modal");
    await expectModalVisible(modal);
    await modal.getByLabel("Folder").fill(missing);
    await modal.getByTestId("backup-test").click();
    await expect(modal.getByTestId("backup-test-result")).toContainText("The folder was not found");
    expect(fs.existsSync(missing)).toBe(false);
  });

  test("configure folder, back up and remove", async ({ page }) => {
    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-modal");
    await expectModalVisible(modal);

    // relative paths are rejected by the folder test
    await modal.getByLabel("Folder").fill("evcc");
    await modal.getByTestId("backup-test").click();
    await expect(modal.getByTestId("backup-test-result")).toContainText(
      "The folder is missing or not an absolute path"
    );
    await expect(modal.getByTestId("backup-test-result")).toContainText("must be absolute");

    // valid folder
    await modal.getByLabel("Folder").fill(backupDir);
    await modal.getByTestId("backup-test").click();
    await expect(modal.getByTestId("backup-test-result")).toContainText("Folder is writable");

    await modal.getByLabel("Frequency").selectOption("weekly");
    await modal.getByLabel("Day of week").selectOption({ label: "Wednesday" });
    await modal.getByLabel("Time").fill("04:30");
    await modal.getByLabel("Number of backups").fill("3");
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);

    await restart();

    await expect(page.getByTestId("backup")).toContainText(["Folder", backupDir].join(""));

    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await expect(modal.getByLabel("Folder")).toHaveValue(backupDir);
    await expect(modal.getByLabel("Day of week")).toHaveValue("3");
    await expect(modal.getByLabel("Time")).toHaveValue("04:30");
    await expect(modal.getByLabel("Number of backups")).toHaveValue("3");

    // back up now creates a compressed file
    await modal.getByTestId("backup-run").click();
    await expect(modal.getByTestId("backup-status")).toContainText("Backup created");
    const files = fs.readdirSync(backupDir).filter((f) => f.endsWith(".db.gz"));
    expect(files).toHaveLength(1);
    await expect(modal.getByTestId("backup-status")).toContainText(files[0]!);
    await expect(modal.getByTestId("backup-last-success")).toContainText(files[0]!);
    await modal.getByRole("button", { name: "Cancel" }).click();
    await expectModalHidden(modal);

    // the last backup is found in the folder after a restart
    await restart();
    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await expect(modal.getByTestId("backup-last-success")).toContainText(files[0]!);

    // remove
    await modal.getByRole("button", { name: "Remove" }).click();
    await expectModalHidden(modal);
    await restart();
    await expect(page.getByTestId("backup")).toContainText(["Configured", "no"].join(""));
  });
});
