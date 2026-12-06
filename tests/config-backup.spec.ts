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
    await expect(modal.getByTestId("backup-status")).toContainText("Access denied");

    await expect(modal.getByTestId("backup-health")).toHaveText("The last backup failed.");
    await expect(modal.getByText("Access denied")).toHaveCount(1);
    await expect(modal.getByTestId("backup-health")).toHaveClass(/alert-danger/);
    await expect(modal.getByTestId("backup-last-error")).toContainText("Access denied");
    await expect(modal.getByTestId("backup-last-error")).toContainText("permission denied");

    await modal.getByRole("button", { name: "Cancel" }).click();
    await expectModalHidden(modal);
    const lastBackup = page.getByTestId("backup").getByTestId("device-tag-lastBackup");
    await expect(lastBackup).toContainText("failed");
    await expect(lastBackup.locator(".value")).toHaveClass(/value--error/);
  });

  test("overdue backup is shown as warning", async ({ page }) => {
    // the newest backup in the folder tells when the last backup happened
    const old = new Date(Date.now() - 2 * 24 * 60 * 60 * 1000);
    const pad = (n: number) => String(n).padStart(2, "0");
    const ts = `${old.getFullYear()}-${pad(old.getMonth() + 1)}-${pad(old.getDate())}--${pad(old.getHours())}-${pad(old.getMinutes())}-${pad(old.getSeconds())}`;
    fs.writeFileSync(path.join(backupDir, `evcc-backup-${ts}.db.gz`), "old");

    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-modal");
    await expectModalVisible(modal);
    await modal.getByLabel("Folder").fill(backupDir);
    await modal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(modal);
    await restart();

    const lastBackup = page.getByTestId("backup").getByTestId("device-tag-lastBackup");
    await expect(lastBackup).toContainText("2 days ago");
    await expect(lastBackup.locator(".value")).toHaveClass(/value--warning/);

    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await expect(modal.getByTestId("backup-health")).toHaveText(
      "The last successful backup is older than scheduled."
    );
    await expect(modal.getByTestId("backup-health")).toHaveClass(/alert-warning/);
    await expect(modal.getByTestId("backup-stored")).toContainText("1 of max. 7 backups");
  });

  test("configure folder, back up and remove", async ({ page }) => {
    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-modal");
    await expectModalVisible(modal);

    // relative paths are rejected by the folder test
    await modal.getByLabel("Folder").fill("evcc");
    await modal.getByTestId("backup-test").click();
    await expect(modal.getByTestId("backup-test-result")).toHaveClass(/text-danger/);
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
    await expect(modal.getByTestId("backup-health")).toContainText("Automatic backup is working");
    await modal.getByRole("button", { name: "Cancel" }).click();
    await expectModalHidden(modal);

    // the backup is offered for restore
    await page.getByRole("button", { name: "Backup & Restore" }).click();
    const restoreModal = page.getByTestId("backup-restore-modal");
    await expectModalVisible(restoreModal);
    await restoreModal.getByLabel("From the automatic backup folder").check();
    const option = restoreModal.getByTestId("restore-folder-file").locator("option");
    await expect(option).toHaveCount(1);

    // shown in the instance time zone (file name), not in the browser time zone
    const [, hh, mm] = files[0]!.match(/--(\d{2})-(\d{2})-\d{2}\.db\.gz$/)!;
    const hour = Number(hh);
    const h12 = `${hour % 12 || 12}:${mm}\\s?${hour < 12 ? "AM" : "PM"}`;
    await expect(option).toHaveText(new RegExp(`(\\b${hh}:${mm}\\b|${h12})`));
    await page.keyboard.press("Escape");
    await expectModalHidden(restoreModal);

    // remove
    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await modal.getByRole("button", { name: "Remove" }).click();
    await expectModalHidden(modal);
    await restart();
    await expect(page.getByTestId("backup")).toContainText(["Configured", "no"].join(""));
  });
});
