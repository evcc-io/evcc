import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalHidden, expectModalVisible, openMoreMenu } from "./utils";
test.use({ baseURL: baseUrl() });

const BASIC = "basics.evcc.yaml";

test("set initial password", async ({ page }) => {
  await start(BASIC, undefined, ["--disable-onboarding"]);
  await page.goto("/");

  // wizard takes over, password first
  const modal = page.getByTestId("onboarding-modal");
  await expectModalVisible(modal);
  await modal.getByRole("button", { name: "Get started" }).click();
  await expect(modal.getByRole("heading", { name: "Set Administrator Password" })).toBeVisible();

  // should not be closable via ESC or outside click
  await page.keyboard.press("Escape");
  await expectModalVisible(modal);
  await page.click("body");
  await expectModalVisible(modal);

  // empty password
  await modal.getByRole("button", { name: "Create password" }).click();
  await expect(modal.getByText("Password should not be empty")).toBeVisible();

  // invalid repeat
  await modal.getByLabel("New password").fill("foo");
  await modal.getByLabel("Repeat password").fill("bar");
  await modal.getByRole("button", { name: "Create password" }).click();
  await expect(modal.getByText("Passwords do not match")).toBeVisible();

  // success
  await modal.getByLabel("New password").fill("secret");
  await modal.getByLabel("Repeat password").fill("secret");
  await modal.getByRole("button", { name: "Create password" }).click();
  await expect(modal.getByRole("heading", { name: "Your site" })).toBeVisible();
  await modal.getByRole("button", { name: "Skip setup" }).click();
  await expectModalHidden(modal);

  await stop();
});

test("login", async ({ page }) => {
  await start(BASIC, "password.sql", ["--disable-onboarding"]);
  await page.goto("/");

  // go to config
  await openMoreMenu(page);
  await page.getByRole("link", { name: "Configuration" }).click();

  // login modal
  const login = page.getByTestId("login-modal");
  await expectModalVisible(login);
  await expect(login.getByRole("heading", { name: "Authentication" })).toBeVisible();

  // enter wrong password
  await login.getByLabel("Administrator Password").fill("wrong");
  await login.getByRole("button", { name: "Login" }).click();
  await expect(login.getByText("Password is invalid.")).toBeVisible();

  // enter correct password
  await login.getByLabel("Administrator Password").fill("secret");
  await login.getByRole("button", { name: "Login" }).click();
  await expectModalHidden(login);
  await expect(page.getByRole("heading", { name: "Configuration" })).toBeVisible();

  await stop();
});

test("http iframe hint", async ({ page }) => {
  await start(BASIC, "password.sql", ["--disable-onboarding"]);
  await page.goto("/");

  // go to config
  await openMoreMenu(page);
  await page.getByRole("link", { name: "Configuration" }).click();

  // login modal
  const login = page.getByTestId("login-modal");
  await expectModalVisible(login);
  await expect(login.getByRole("heading", { name: "Authentication" })).toBeVisible();

  // rewrite api call to simulate lost auth cookie
  await page.route("**/api/auth/status", (route) => {
    route.fulfill({ status: 200, body: "false" });
  });

  // enter correct password
  await login.getByLabel("Administrator Password").fill("secret");
  await login.getByRole("button", { name: "Login" }).click();

  // iframe hint visible (login-iframe-hint)
  await expect(login.getByTestId("login-iframe-hint")).toBeVisible();

  await stop();
});

test("update password", async ({ page }) => {
  await start(BASIC, "password.sql", ["--disable-onboarding"]);

  const oldPassword = "secret";
  const newPassword = "newsecret";

  // login modal
  await page.goto("/#/config");
  const loginModal = page.getByTestId("login-modal");
  await expectModalVisible(loginModal);
  await loginModal.getByLabel("Administrator Password").fill(oldPassword);
  await loginModal.getByRole("button", { name: "Login" }).click();
  await expectModalHidden(loginModal);

  // open security overview, then change password
  await page.getByTestId("generalconfig-security").getByRole("button", { name: "edit" }).click();
  const securityModal = page.getByTestId("security-modal");
  await expectModalVisible(securityModal);
  await securityModal.getByRole("button", { name: "Update password" }).click();
  const modal = page.getByTestId("password-update-modal");
  await expectModalVisible(modal);
  await expect(modal.getByRole("heading", { name: "Update Administrator Password" })).toBeVisible();
  await modal.getByLabel("Current password").fill(oldPassword);
  await modal.getByLabel("New password").fill(newPassword);
  await modal.getByLabel("Repeat password").fill(newPassword);
  await modal.getByRole("button", { name: "Update Password" }).click();
  await expect(
    modal.getByRole("heading", { name: "Update Administrator Password" })
  ).not.toBeVisible();

  // close security modal that reappears underneath
  await expectModalVisible(securityModal);
  await page.keyboard.press("Escape");
  await expectModalHidden(securityModal);

  // logout
  const menu = await openMoreMenu(page);
  await menu.getByRole("button", { name: "Logout" }).click();

  // should be redirected to home page after logout
  await expect(page).toHaveURL("/#/");

  // login modal
  const menu2 = await openMoreMenu(page);
  await expect(menu2.getByRole("button", { name: "Logout" })).not.toBeVisible();
  await menu2.getByRole("link", { name: "Configuration" }).click();
  const loginNew = page.getByTestId("login-modal");
  await expectModalVisible(loginNew);
  await loginNew.getByLabel("Administrator Password").fill(newPassword);
  await loginNew.getByRole("button", { name: "Login" }).click();
  await expect(page.getByRole("heading", { name: "Configuration" })).toBeVisible();
  await expectModalHidden(loginNew);

  // revert to old password
  await page.getByTestId("generalconfig-security").getByRole("button", { name: "edit" }).click();
  await expectModalVisible(securityModal);
  await securityModal.getByRole("button", { name: "Update password" }).click();
  await expectModalVisible(modal);
  await modal.getByLabel("Current password").fill(newPassword);
  await modal.getByLabel("New password").fill(oldPassword);
  await modal.getByLabel("Repeat password").fill(oldPassword);
  await modal.getByRole("button", { name: "Update Password" }).click();
  await expect(
    modal.getByRole("heading", { name: "Update Administrator Password" })
  ).not.toBeVisible();

  await stop();
});

test("disable auth", async ({ page }) => {
  await start(BASIC, undefined, ["--disable-auth", "--disable-onboarding"]);
  await page.goto("/");

  // no setup wizard
  await expect(page.getByTestId("onboarding-modal")).toHaveCount(0);

  // configuration page without login
  const menu = await openMoreMenu(page);
  await expect(menu.getByRole("button", { name: "Logout" })).not.toBeVisible();
  await menu.getByRole("link", { name: "Configuration" }).click();
  await expect(page.getByRole("heading", { name: "Configuration" })).toBeVisible();

  await stop();
});

test("session edit requires login", async ({ page, request }) => {
  await start("sessions.evcc.yaml", "sessions.sql", ["--disable-onboarding"]);
  await request.put("/api/auth/password", { data: { current: "", new: "secret" } });

  await page.goto("/#/sessions?year=2023&month=5");
  await page.getByTestId("sessions-entry").nth(0).click();
  const modal = page.getByTestId("session-details");
  await expectModalVisible(modal);
  await modal.getByLabel("Charging point").selectOption("Carport");

  // login replaces the details modal and returns to it
  const login = page.getByTestId("login-modal");
  await expectModalVisible(login);
  await expectModalHidden(modal);
  await login.getByLabel("Administrator Password").fill("secret");
  await login.getByRole("button", { name: "Login" }).click();
  await expectModalHidden(login);
  await expectModalVisible(modal);

  const saved = page.waitForResponse(
    (res) => /\/api\/session\/\d+$/.test(res.url()) && res.request().method() === "PUT"
  );
  await modal.getByLabel("Charging point").selectOption("Carport");
  await saved;
  await page.reload();
  await page.getByTestId("sessions-entry").nth(0).click();
  await expect(modal.getByLabel("Charging point")).toHaveValue("Carport");

  await stop();
});
