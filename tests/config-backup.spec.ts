import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { test, expect, type Page } from "@playwright/test";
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
  fs.chmodSync(backupDir, 0o755);
  fs.rmSync(backupDir, { recursive: true, force: true });
});

async function openModal(page: Page) {
  await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
  const modal = page.getByTestId("backup-restore-modal");
  await expectModalVisible(modal);
  await modal.getByRole("tab", { name: "Automatic" }).click();
  return { modal, auto: modal.getByRole("region", { name: "Automatic backup" }) };
}

async function confirm(page: Page, button: string) {
  const confirmModal = page.getByTestId("backup-restore-confirm-modal");
  await expectModalVisible(confirmModal);
  await confirmModal.getByRole("button", { name: button, exact: true }).click();
  return confirmModal;
}

async function setUp(page: Page, folder: string) {
  const { modal, auto } = await openModal(page);
  await auto.getByLabel("Folder").fill(folder);
  await auto.getByRole("button", { name: "Save", exact: true }).click();
  return { modal, auto };
}

test.describe("automatic backup", async () => {
  test("not configured", async ({ page }) => {
    await expect(page.getByTestId("backup")).toContainText("Backup & Restore");
    await expect(page.getByTestId("backup")).toContainText(["Configured", "no"].join(""));
  });

  test("system section has no separate backup button", async ({ page }) => {
    await expect(
      page.getByTestId("config-system").getByRole("button", { name: "Backup & Restore" })
    ).toHaveCount(0);
  });

  test("missing folder is not created", async ({ page }) => {
    // e.g. a USB stick that is not mounted
    const missing = path.join(backupDir, "usb");

    const { auto } = await setUp(page, missing);
    await expect(auto.getByRole("alert")).toContainText("The folder was not found");
    expect(fs.existsSync(missing)).toBe(false);
  });

  test("relative folder is rejected", async ({ page }) => {
    const { auto } = await setUp(page, "evcc");
    await expect(auto.getByRole("alert")).toContainText(
      "The folder is missing or not an absolute path"
    );
    await expect(auto.getByRole("alert")).toContainText("must be absolute");
  });

  test("encrypted", async ({ page }) => {
    const { auto } = await openModal(page);
    await auto.getByLabel("Folder").fill(backupDir);
    await auto.getByLabel("Encrypt backup").check();
    await auto.getByLabel("Backup password").fill("backup-secret");
    await auto.getByLabel("Repeat password").fill("other");
    await auto.getByRole("button", { name: "Save", exact: true }).click();
    await expect(auto).toContainText("Passwords do not match");

    await auto.getByLabel("Repeat password").fill("backup-secret");
    await auto.getByRole("button", { name: "Save", exact: true }).click();
    await expect(auto).toContainText("Next backup");

    await expect(auto).toContainText(["Encrypted", "yes"].join(""));
    await auto.getByRole("button", { name: "Back up now" }).click();
    await expectModalHidden(await confirm(page, "Back up now"));
    await expect(auto.getByRole("status")).toContainText(".db.gz.age");

    // the password is kept when the plan is changed
    await auto.getByRole("button", { name: "Edit" }).click();
    await expect(auto.getByLabel("Encrypt backup")).toBeChecked();
    await expect(auto.getByLabel("Backup password")).toHaveValue("***");
    await auto.getByLabel("Number of backups").fill("3");
    await auto.getByRole("button", { name: "Save", exact: true }).click();
    await expect(auto).toContainText("Next backup");
  });

  test("failed backup is shown and explained", async ({ page }) => {
    const { modal, auto } = await setUp(page, backupDir);
    await expectModalVisible(modal);
    await expect(auto).toContainText("Next backup");

    // the folder becomes read-only after saving
    fs.chmodSync(backupDir, 0o555);

    await auto.getByRole("button", { name: "Back up now" }).click();
    await expectModalHidden(await confirm(page, "Back up now"));
    await expect(auto).toContainText("Last error");
    await expect(auto).toContainText("Access denied");
    await expect(auto).toContainText("permission denied");
    await expect(auto.getByText("Access denied")).toHaveCount(1);

    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);
    await expect(page.getByTestId("backup")).toContainText(["Last backup", "failed"].join(""));
  });

  test("configure folder, back up and remove without restart", async ({ page }) => {
    const { modal, auto } = await openModal(page);
    await auto.getByLabel("Folder").fill(backupDir);
    await auto.getByLabel("Schedule").selectOption({ label: "every Wednesday" });
    await auto.getByLabel("Time").fill("04:30");
    await auto.getByLabel("Number of backups").fill("3");
    await auto.getByRole("button", { name: "Save", exact: true }).click();

    // active immediately
    await expectModalVisible(modal);
    await expect(auto).toContainText(backupDir);
    await expect(auto).toContainText("Next backup");

    await auto.getByRole("button", { name: "Edit" }).click();
    await expect(auto.getByLabel("Folder")).toHaveValue(backupDir);
    await expect(auto.getByLabel("Schedule")).toHaveValue("3");
    await expect(auto.getByLabel("Time")).toHaveValue("04:30");
    await expect(auto.getByLabel("Number of backups")).toHaveValue("3");
    await auto.getByRole("button", { name: "Cancel" }).click();

    // back up now creates a compressed file
    await auto.getByRole("button", { name: "Back up now" }).click();
    await expectModalHidden(await confirm(page, "Back up now"));
    await expect(auto.getByRole("status")).toContainText("Backup created");
    const files = fs.readdirSync(backupDir).filter((f) => f.endsWith(".db.gz"));
    expect(files).toHaveLength(1);
    await expect(auto.getByRole("status")).toContainText(files[0]!);

    await modal.getByRole("button", { name: "Close" }).click();
    await expectModalHidden(modal);
    await expect(page.getByTestId("backup")).toContainText("Last backup");

    // the last backup is found in the folder after a restart
    await restart();
    const reopened = await openModal(page);
    await expect(reopened.auto).toContainText("Next backup");
    await expect(reopened.auto).not.toContainText("none yet");

    // remove
    await reopened.auto.getByRole("button", { name: "Edit" }).click();
    await reopened.auto.getByRole("button", { name: "Remove", exact: true }).click();
    await expectModalHidden(await confirm(page, "Remove"));
    await expectModalVisible(reopened.modal);
    await expect(reopened.auto.getByLabel("Folder")).toHaveValue("");
    await reopened.modal.getByRole("button", { name: "Close" }).click();
    await expect(page.getByTestId("backup")).toContainText(["Configured", "no"].join(""));
    expect(fs.readdirSync(backupDir)).toEqual(files);
  });
});
