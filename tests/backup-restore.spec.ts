import { test, expect, type Locator, type Page } from "@playwright/test";
import { start, stop, baseUrl, restart } from "./evcc";
import {
  openMoreMenu,
  expectModalVisible,
  expectModalHidden,
  enableAppContext,
  expectAppEvent,
} from "./utils";
import fs from "fs";
import os from "os";
import path from "path";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

const ADMIN_PASSWORD = "secret";
const AUTH_FLAGS = ["--disable-onboarding"];
const INITIAL_TITLE = "My Home Base";
const CHANGED_TITLE = "Changed Title";

async function login(page: Page) {
  const loginModal = page.getByTestId("login-modal");
  await expectModalVisible(loginModal);
  await loginModal.getByLabel("Administrator Password", { exact: true }).fill(ADMIN_PASSWORD);
  await loginModal.getByRole("button", { name: "Login" }).click();
  await expectModalHidden(loginModal);
}

async function setTitle(page: Page, title: string) {
  await page.getByTestId("generalconfig-site").getByRole("button", { name: "edit" }).click();
  const titleModal = page.getByTestId("site-modal");
  await expectModalVisible(titleModal);
  await titleModal.getByLabel("Title").fill(title);
  await titleModal.getByRole("button", { name: "Save" }).click();
  await expectModalHidden(titleModal);
  await expect(page.getByTestId("generalconfig-site")).toContainText(title);
}

async function openBackupConfirm(page: Page): Promise<Locator> {
  await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
  const modal = page.getByTestId("backup-restore-modal");
  await expectModalVisible(modal);
  await modal.getByRole("button", { name: "Download backup..." }).click();
  const confirmModal = page.getByTestId("backup-restore-confirm-modal");
  await expectModalVisible(confirmModal);
  return confirmModal;
}

async function openRestoreConfirm(page: Page, file: string): Promise<Locator> {
  await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
  const modal = page.getByTestId("backup-restore-modal");
  await expectModalVisible(modal);
  const fileChooserPromise = page.waitForEvent("filechooser");
  await modal.getByText("Browse").click();
  await (await fileChooserPromise).setFiles(file);
  await modal.getByRole("button", { name: "Restore..." }).click();
  const confirmModal = page.getByTestId("backup-restore-confirm-modal");
  await expectModalVisible(confirmModal);
  return confirmModal;
}

async function closeBackupModal(page: Page) {
  const modal = page.getByTestId("backup-restore-modal");
  await expectModalVisible(modal);
  await modal.getByRole("button", { name: "Close" }).click();
  await expectModalHidden(modal);
}

async function expectRestored(page: Page, flags?: string[]) {
  await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "false");
  await restart(undefined, flags, true);
  await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "true");

  // redirects to main ui
  await expect(page).toHaveURL("/#/");
  await page.goto("/#/config");
  await expect(page.getByTestId("generalconfig-site")).toContainText(INITIAL_TITLE);
}

test.describe("reset", async () => {
  test("reset sessions", async ({ page }) => {
    await start(undefined, "sessions.sql");

    // check sessions
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("sessions-entry")).toHaveCount(4);

    // open backup & restore modal
    await openMoreMenu(page);
    await page.getByRole("link", { name: "Configuration" }).click();
    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-restore-modal");
    await expectModalVisible(modal);

    // reset
    await expect(modal.getByRole("button", { name: "Reset..." })).toBeDisabled();
    await modal.getByRole("checkbox", { name: "Charging sessions" }).check();
    await modal.getByRole("button", { name: "Reset..." }).click();
    const confirmModal = page.getByTestId("backup-restore-confirm-modal");
    await expectModalVisible(confirmModal);
    await expect(
      confirmModal.getByLabel("Administrator Password", { exact: true })
    ).not.toBeVisible(); // disable auth mode
    await confirmModal.getByRole("button", { name: "Reset & restart" }).click();
    await expectModalHidden(confirmModal);
    await expectModalHidden(modal);
    await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "false");

    // manual restart
    await restart(undefined, undefined, true);
    await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "true");

    // verify sessions deleted
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("sessions-entry")).toHaveCount(0);
    await stop();
  });

  test("reset settings", async ({ page }) => {
    const title = "Home base";

    await start(undefined, "sessions.sql");

    // create grid meter and title via UI
    await page.goto("/#/config");
    await page.getByTestId("add-grid").click();
    const meterModal = page.getByTestId("meter-modal");
    await expectModalVisible(meterModal);
    await meterModal.getByLabel("Manufacturer").selectOption("Demo meter");
    await meterModal.getByLabel("Power").fill("2000");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);
    await page.getByTestId("generalconfig-site").getByRole("button", { name: "edit" }).click();
    const titleModal = page.getByTestId("site-modal");
    await expectModalVisible(titleModal);
    await titleModal.getByLabel("Title").fill(title);
    await titleModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(titleModal);

    // restart to apply
    await restart();

    // verify changes are present
    await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "true");
    await expect(page.getByTestId("grid")).toBeVisible();
    await expect(page.getByTestId("generalconfig-site")).toContainText(title);

    // reset settings only
    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-restore-modal");
    await expectModalVisible(modal);
    await expect(modal.getByRole("button", { name: "Reset..." })).toBeDisabled();
    await modal.getByRole("checkbox", { name: "Settings" }).check();
    await modal.getByRole("button", { name: "Reset..." }).click();
    const confirmModal = page.getByTestId("backup-restore-confirm-modal");
    await expectModalVisible(confirmModal);
    await expect(
      confirmModal.getByLabel("Administrator Password", { exact: true })
    ).not.toBeVisible(); // disable auth mode
    await confirmModal.getByRole("button", { name: "Reset & restart" }).click();
    await expectModalHidden(confirmModal);
    await expectModalHidden(modal);
    await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "false");

    await restart(undefined, ["--disable-auth"], true);

    // verify welcome message
    await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "true");
    await expect(page.getByTestId("onboarding-modal")).toBeVisible();

    // verify sessions
    await page.goto("/#/sessions?year=2023&month=5");
    await expect(page.getByTestId("sessions-entry")).toHaveCount(4);

    // verify deleted config and settings
    await page.goto("/#/config");
    await expect(page.getByTestId("grid")).not.toBeVisible();
    await expect(page.getByTestId("generalconfig-site")).not.toContainText(title);
    await stop();
  });
});

test.describe("backup and restore", async () => {
  test("unencrypted", async ({ page }, testInfo) => {
    await start();
    await page.goto("/#/config");
    await setTitle(page, INITIAL_TITLE);

    // create grid meter
    await page.getByTestId("add-grid").click();
    const meterModal = page.getByTestId("meter-modal");
    await expectModalVisible(meterModal);
    await meterModal.getByLabel("Manufacturer").selectOption("Demo meter");
    await meterModal.getByLabel("Power").fill("2000");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);
    await expect(page.getByTestId("grid")).toBeVisible();

    // download backup
    const backupConfirmModal = await openBackupConfirm(page);
    await backupConfirmModal.getByRole("checkbox", { name: "Encrypt backup" }).uncheck();
    await expect(backupConfirmModal).toContainText(
      "The file contains your passwords and access tokens in readable form."
    );
    await expect(backupConfirmModal.getByLabel("Backup password")).not.toBeVisible();
    const downloadPromise = page.waitForEvent("download");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    const download = await downloadPromise;
    await expectModalHidden(backupConfirmModal);
    await closeBackupModal(page);

    expect(download.suggestedFilename()).toContain("evcc-backup-");
    expect(download.suggestedFilename()).not.toContain(".age");
    const file = testInfo.outputPath(download.suggestedFilename());
    await download.saveAs(file);
    expect(fs.readFileSync(file).subarray(0, 15).toString()).toBe("SQLite format 3");

    // change title and delete meter
    await setTitle(page, CHANGED_TITLE);
    await page.getByTestId("grid").getByRole("button", { name: "edit" }).click();
    const gridModal = page.getByTestId("meter-modal");
    await expectModalVisible(gridModal);
    await gridModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(gridModal);
    await expect(page.getByTestId("grid")).not.toBeVisible();

    // restore
    const restoreConfirmModal = await openRestoreConfirm(page, file);
    await expect(restoreConfirmModal.getByLabel("Backup password")).not.toBeVisible();
    await restoreConfirmModal.getByRole("button", { name: "Restore & restart" }).click();
    await expectModalHidden(restoreConfirmModal);
    await expectRestored(page);
    await expect(page.getByTestId("grid")).toBeVisible();
    await stop();
  });

  test("encrypted with backup password", async ({ page }, testInfo) => {
    const backupPassword = "bäckup-päss€";

    await start();
    await page.goto("/#/config");
    await setTitle(page, INITIAL_TITLE);

    // download backup
    const backupConfirmModal = await openBackupConfirm(page);
    await expect(
      backupConfirmModal.getByRole("checkbox", { name: "Encrypt backup" })
    ).toBeChecked();
    await expect(
      backupConfirmModal.getByLabel("Administrator Password", { exact: true })
    ).not.toBeVisible();
    await backupConfirmModal.getByLabel("Backup password").fill("   ");
    await backupConfirmModal.getByLabel("Repeat password").fill("   ");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    await expect(
      backupConfirmModal.getByText("Password must not start or end with a space.")
    ).toBeVisible();
    await backupConfirmModal.getByLabel("Backup password").fill(backupPassword);
    await backupConfirmModal.getByLabel("Repeat password").fill("typo");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    await expect(backupConfirmModal.getByText("Passwords do not match")).toBeVisible();
    await backupConfirmModal.getByLabel("Repeat password").fill(backupPassword);
    const downloadPromise = page.waitForEvent("download");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    const download = await downloadPromise;
    await expectModalHidden(backupConfirmModal);
    await closeBackupModal(page);

    expect(download.suggestedFilename()).toContain(".db.age");
    const file = testInfo.outputPath(download.suggestedFilename());
    await download.saveAs(file);
    expect(fs.readFileSync(file).subarray(0, 21).toString()).toBe("age-encryption.org/v1");

    await setTitle(page, CHANGED_TITLE);

    // restore
    const restoreConfirmModal = await openRestoreConfirm(page, file);
    await expect(restoreConfirmModal).toContainText(
      "The backup is encrypted. Enter the password that was used when it was created."
    );
    await restoreConfirmModal.getByLabel("Backup password").fill("wrong");
    await restoreConfirmModal.getByRole("button", { name: "Restore & restart" }).click();
    await expect(restoreConfirmModal.getByText("Backup password is incorrect.")).toBeVisible();
    await restoreConfirmModal.getByLabel("Backup password").fill(backupPassword);
    await restoreConfirmModal.getByRole("button", { name: "Restore & restart" }).click();
    await expectModalHidden(restoreConfirmModal);
    await expectRestored(page);
    await stop();
  });

  test("encrypted with admin password", async ({ page }, testInfo) => {
    await start(undefined, "password.sql", AUTH_FLAGS);
    await page.goto("/#/config");
    await login(page);
    await setTitle(page, INITIAL_TITLE);

    // download backup
    const backupConfirmModal = await openBackupConfirm(page);
    await expect(
      backupConfirmModal.getByRole("checkbox", { name: "Encrypt backup" })
    ).toBeChecked();
    await expect(backupConfirmModal).toContainText(
      "Protected with your administrator password. You need this password to restore the backup."
    );
    await expect(backupConfirmModal.getByLabel("Backup password")).not.toBeVisible();
    const passwordField = backupConfirmModal.getByLabel("Administrator Password", { exact: true });
    await passwordField.fill("wrongpassword");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    await expect(backupConfirmModal.getByText("Password is invalid.")).toBeVisible();
    await passwordField.fill(ADMIN_PASSWORD);
    const downloadPromise = page.waitForEvent("download");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    const download = await downloadPromise;
    await expectModalHidden(backupConfirmModal);
    await closeBackupModal(page);

    expect(download.suggestedFilename()).toContain(".db.age");
    const file = testInfo.outputPath(download.suggestedFilename());
    await download.saveAs(file);
    expect(fs.readFileSync(file).subarray(0, 21).toString()).toBe("age-encryption.org/v1");

    await setTitle(page, CHANGED_TITLE);

    // restore
    const restoreConfirmModal = await openRestoreConfirm(page, file);
    await expect(restoreConfirmModal.getByLabel("Backup password")).not.toBeVisible();
    await restoreConfirmModal
      .getByLabel("Administrator Password", { exact: true })
      .fill(ADMIN_PASSWORD);
    await restoreConfirmModal.getByRole("button", { name: "Restore & restart" }).click();
    await expectModalHidden(restoreConfirmModal);
    await expectRestored(page, AUTH_FLAGS);
    await stop();
  });

  test("unencrypted with admin password", async ({ page }) => {
    await start(undefined, "password.sql", AUTH_FLAGS);
    await page.goto("/#/config");
    await login(page);

    const backupConfirmModal = await openBackupConfirm(page);
    await backupConfirmModal.getByRole("checkbox", { name: "Encrypt backup" }).uncheck();
    await backupConfirmModal
      .getByLabel("Administrator Password", { exact: true })
      .fill(ADMIN_PASSWORD);
    const downloadPromise = page.waitForEvent("download");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    const download = await downloadPromise;

    expect(download.suggestedFilename()).toContain("evcc-backup-");
    expect(download.suggestedFilename()).not.toContain(".age");
    await stop();
  });

  test("restore with different password", async ({ page }, testInfo) => {
    const backupPassword = "previous-secret";

    await start(undefined, "password.sql", AUTH_FLAGS);
    await page.goto("/#/config");
    await login(page);
    await setTitle(page, INITIAL_TITLE);

    const backup = await page.request.get("/api/db/backup", {
      headers: { "X-Admin-Password": ADMIN_PASSWORD, "X-Backup-Password": backupPassword },
    });
    expect(backup.status()).toBe(200);
    const file = testInfo.outputPath("backup.db.age");
    fs.writeFileSync(file, await backup.body());

    await setTitle(page, CHANGED_TITLE);

    const restoreConfirmModal = await openRestoreConfirm(page, file);
    await expect(restoreConfirmModal.getByLabel("Backup password")).not.toBeVisible();
    await restoreConfirmModal
      .getByLabel("Administrator Password", { exact: true })
      .fill(ADMIN_PASSWORD);
    await restoreConfirmModal.getByRole("button", { name: "Restore & restart" }).click();
    await expect(restoreConfirmModal).toContainText(
      "The backup is encrypted. Enter the password that was used when it was created."
    );
    await restoreConfirmModal.getByLabel("Backup password").fill("wrong");
    await restoreConfirmModal.getByRole("button", { name: "Restore & restart" }).click();
    await expect(restoreConfirmModal.getByText("Backup password is incorrect.")).toBeVisible();
    await restoreConfirmModal.getByLabel("Backup password").fill(backupPassword);
    await restoreConfirmModal.getByRole("button", { name: "Restore & restart" }).click();
    await expectModalHidden(restoreConfirmModal);
    await expectRestored(page, AUTH_FLAGS);
    await stop();
  });
});

test.describe("automatic backup", async () => {
  test.afterEach(async () => {
    await stop();
  });

  test("requires admin password", async ({ page }) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "evcc-backup-test-"));
    await start(undefined, "password.sql", ["--disable-onboarding"]);
    await page.goto("/#/config");

    const loginModal = page.getByTestId("login-modal");
    await expectModalVisible(loginModal);
    await loginModal.getByLabel("Password").fill("secret");
    await loginModal.getByRole("button", { name: "Login" }).click();
    await expectModalHidden(loginModal);

    await page.getByTestId("backup").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("backup-restore-modal");
    await expectModalVisible(modal);
    await modal.getByRole("tab", { name: "Automatic" }).click();
    const auto = modal.getByRole("region", { name: "Automatic backup" });
    await auto.getByLabel("Folder").fill(dir);
    await auto.getByRole("button", { name: "Save", exact: true }).click();

    const confirmModal = page.getByTestId("backup-restore-confirm-modal");
    await expectModalVisible(confirmModal);
    const passwordField = confirmModal.getByLabel("Administrator Password");
    const save = confirmModal.getByRole("button", { name: "Save", exact: true });

    // logged in session alone is not enough
    await passwordField.fill("wrongpassword");
    await save.click();
    await expect(confirmModal.getByText("Password is invalid.")).toBeVisible();

    await passwordField.fill("secret");
    await save.click();
    await expectModalHidden(confirmModal);
    await expectModalVisible(modal);
    await expect(auto).toContainText(dir);

    // running a backup needs the password as well
    await auto.getByRole("button", { name: "Back up now" }).click();
    await expectModalVisible(confirmModal);
    await passwordField.fill("secret");
    await confirmModal.getByRole("button", { name: "Back up now" }).click();
    await expectModalHidden(confirmModal);
    await expect(auto.getByRole("status")).toContainText("evcc-backup-");
    fs.rmSync(dir, { recursive: true, force: true });
  });
});

test.describe("backup in app context", async () => {
  test("download dispatches GET event with password headers", async ({ page }) => {
    await enableAppContext(page);
    await start();
    await page.goto("/#/config");

    const backupConfirmModal = await openBackupConfirm(page);
    await backupConfirmModal.getByLabel("Backup password").fill("bäckup");
    await backupConfirmModal.getByLabel("Repeat password").fill("bäckup");
    await backupConfirmModal.getByRole("button", { name: "Download backup" }).click();
    // native http clients need ascii header values
    expect(await expectAppEvent(page)).toMatchObject({
      type: "download",
      url: expect.stringContaining("/api/db/backup"),
      headers: { "X-Admin-Password": "", "X-Backup-Password": "=?UTF-8?B?YsOkY2t1cA==?=" },
    });
    await stop();
  });
});
