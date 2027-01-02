import { test, expect, type Page, type Locator } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import { startSimulator, stopSimulator, simulatorHost } from "./simulator";
import {
  expectModalVisible,
  expectModalHidden,
  editorClear,
  editorPaste,
  newLoadpoint,
} from "./utils";

const CONFIG_YAML = "config-circuit.evcc.yaml";
const CONFIG_CIRCUITS_LEGACY = "config-circuits.sql";
const CONFIG_FAST = "fast.evcc.yaml";
const CONFIG_CIRCUIT_TREE = "config-circuit-tree.sql";

test.use({ baseURL: baseUrl() });
test.describe.configure({ mode: "parallel" });

test.afterEach(async () => {
  await stop();
});

async function validateCircuitsTags(page: Page) {
  const loadpoints = page.getByTestId("loadpoint");

  await expect(loadpoints).toHaveCount(2);
  await expect(loadpoints.nth(0)).toContainText("Power1.0 kW");
  await expect(loadpoints.nth(1)).toContainText("Power1.0 kW");

  await expect(page.getByTestId("circuits")).toHaveCount(1);
  // the current of the main circuit is the offered current of the loadpoints, it changes with their first update
  await expect(page.getByTestId("circuits")).toContainText(
    new RegExp(
      [
        "Main",
        "\\d+\\.\\d / 16\\.0",
        "A",
        "2\\.0 / 10\\.0",
        "kW",
        "Carport 1",
        "1\\.0 kW",
        "Carport 2",
        "1\\.0 kW",
        "Child",
        "0\\.0 / 10\\.0",
        "A",
        "0\\.0",
        "kW",
      ].join("")
    )
  );
}

// loadpoint with a 1 kW charging demo charger, advanced section open
async function newChargingLoadpoint(page: Page, title: string) {
  await newLoadpoint(page, title);
  const lpModal = page.getByTestId("loadpoint-modal");
  await lpModal.getByRole("button", { name: "Add charger" }).click();
  const chargerModal = page.getByTestId("charger-modal");
  await expectModalVisible(chargerModal);
  await chargerModal.getByLabel("Manufacturer").selectOption("Demo charger");
  await chargerModal.getByLabel("Charge status").selectOption("C");
  await chargerModal.getByLabel("Power").fill("1000");
  await chargerModal.getByRole("radio", { name: "Enabled: Yes" }).click();
  await chargerModal.getByRole("button", { name: "Save" }).click();
  await expectModalHidden(chargerModal);
  await expectModalVisible(lpModal);
  await lpModal.getByRole("link", { name: "Advanced configuration" }).click();
  await expect(lpModal.getByLabel("Circuit")).toBeVisible();
  return lpModal;
}

test.describe("circuit", async () => {
  test("from yaml", async ({ page }) => {
    await start(CONFIG_YAML);
    await page.goto("/#/config");
    await validateCircuitsTags(page);
  });

  test("via legacy ui", async ({ page }) => {
    await start(undefined, CONFIG_CIRCUITS_LEGACY);
    await page.goto("/#/config");

    const card = page.getByTestId("circuits");
    await expect(card).toBeVisible();
    await expect(card).toContainText(["Configured", "no"].join(""));

    await card.getByRole("button", { name: "edit" }).click();
    const circuitsModal = page.getByTestId("circuits-legacy-modal");
    await expectModalVisible(circuitsModal);

    // check for new configuration notice
    await expect(circuitsModal.getByRole("alert")).toContainText(
      "New circuits configuration available"
    );
    await circuitsModal.getByRole("button", { name: "Cancel" }).click();
    await expectModalHidden(circuitsModal);

    // add missing configuration via ui to be able to validate circuit references
    for (const [loadpointName, circuitName] of [
      ["Carport 1", "main"],
      ["Carport 2", "main"],
    ]) {
      const lpModal = await newChargingLoadpoint(page, loadpointName);
      await lpModal.getByLabel("Circuit").selectOption(circuitName);
      await lpModal.getByRole("button", { name: "Save" }).click();
      await expectModalHidden(lpModal);
    }

    // restart button appears
    const restartButton = page
      .getByTestId("bottom-banner")
      .getByRole("button", { name: "Restart" });
    await expect(restartButton).toBeVisible();

    // restart
    await restart();
    await page.reload();

    await validateCircuitsTags(page);
  });

  test("card shows tree with grid, dedicated and no meter", async ({ page }) => {
    await start(CONFIG_FAST, CONFIG_CIRCUIT_TREE);
    await page.goto("/#/config");

    await expect(page.getByTestId("circuits")).toContainText(
      [
        "Home",
        "12.0 / 32.0",
        "A",
        "8.0 / 20.0",
        "kW",
        "Carport",
        "1.0 / 5.0",
        "kW",
        "Carport",
        "1.0 kW",
        "Workshop in the basement",
        "27.0 / 25.0",
        "A",
        "18.0",
        "kW",
        "Heat pump",
        "2.5 kW",
        "Garage",
        "6.0 / 16.0",
        "A",
        "4.0 / 11.0",
        "kW",
        "Wallbox left",
        "2.0 kW",
        "Wallbox right",
        "0.0 kW",
        "Corner",
        "6.0 / 16.0",
        "A",
        "1.4",
        "kW",
        "Motorbike",
        "1.4 kW",
      ].join("")
    );
  });

  test("assign loadpoints", async ({ page }) => {
    await start(CONFIG_FAST, CONFIG_CIRCUIT_TREE);
    await page.goto("/#/config");
    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    const modal = page.getByTestId("circuits-modal");
    await expectModalVisible(modal);

    const pool = modal.getByRole("list", { name: "Not assigned", exact: true });
    const row = modal.getByRole("listitem", { name: "Wallbox left" });
    const rowIn = (list: string) =>
      modal
        .getByRole("list", { name: list, exact: true })
        .getByRole("listitem", { name: "Wallbox left" });
    const circuit = (title: string) =>
      modal.getByRole("button", { name: `Circuit ${title}`, exact: true });
    const expectMovedTo = async (list: string) => {
      await expect(rowIn(list)).toBeVisible();
      // input is ignored until the assignment is completed
      await expect(circuit("Home")).toBeEnabled();
    };

    // keyboard: select, remove via pool
    await expect(rowIn("Garage")).toBeVisible();
    await row.press("Enter");
    await expect(row).toHaveAttribute("aria-selected", "true");
    await pool.press("Space");
    await expectMovedTo("Not assigned");

    // click: select, assign
    await row.click();
    await circuit("Home").click();
    await expectMovedTo("Home");

    // drag
    const handle = row.getByTestId("drag-handle");
    await handle.dragTo(circuit("Corner"));
    await expectMovedTo("Corner");
    await handle.dragTo(pool);
    await expectMovedTo("Not assigned");
    await handle.dragTo(circuit("Home"));
    await expectMovedTo("Home");

    // change in loadpoint dialog before restart
    await modal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(modal);
    const lpModal = page.getByTestId("loadpoint-modal");
    await page
      .getByTestId("loadpoint")
      .filter({ hasText: "Wallbox left" })
      .getByRole("button", { name: "edit" })
      .click();
    await expectModalVisible(lpModal);
    await expect(lpModal.getByLabel("Circuit")).toHaveValue("db:8");
    await lpModal.getByLabel("Circuit").selectOption({ label: "Corner" });
    await lpModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(lpModal);
    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(modal);
    await expect(rowIn("Corner")).toBeVisible();

    await restart(CONFIG_FAST);
    await page.reload();
    await expectModalVisible(modal);
    await expect(rowIn("Corner")).toBeVisible();
  });

  test("via config ui", async ({ page }) => {
    await start(CONFIG_FAST);
    await page.goto("/#/config");

    const card = page.getByTestId("circuits");
    await card.getByRole("button", { name: "edit" }).click();

    const circuitsModal = page.getByTestId("circuits-modal");
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();

    const circuitModal = page.getByTestId("circuit-modal");
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("Main");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "Static circuit" });
    await circuitModal.getByLabel("Maximum power").fill("10000");
    await circuitModal.getByLabel("Meter Selection").selectOption({ label: "Dedicated meter" });
    await circuitModal.getByTestId("circuit-meter-change").click();

    const meterModal = page.getByTestId("meter-modal");
    await expectModalVisible(meterModal);
    await meterModal.getByLabel("Manufacturer").selectOption("Demo meter");
    await meterModal.getByLabel("Power").fill("1000");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);
    await expectModalVisible(circuitModal);

    await circuitModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);

    const mainCircuit = circuitsModal.getByTestId("circuit-node").filter({ hasText: "Main" });
    await expect(mainCircuit).toBeVisible();
    await expect(mainCircuit).toContainText("Meter");
    await mainCircuit.getByTestId("circuit-add-sub").click();
    await expectModalVisible(circuitModal);
    await expect(circuitModal.getByLabel("Parent circuit")).toHaveValue("Main");
    await circuitModal.getByLabel("Title").fill("Child");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "Static circuit" });
    await circuitModal.getByLabel("Maximum current").fill("10");
    await circuitModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);

    await circuitsModal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(circuitsModal);

    for (const [loadpointName, circuitName] of [
      ["Carport 1", "Main"],
      ["Carport 2", "Main"],
    ]) {
      const lpModal = await newChargingLoadpoint(page, loadpointName);
      const circuitOption = lpModal.getByRole("option", { name: new RegExp(circuitName) });
      const circuitValue = await circuitOption.getAttribute("value");
      await lpModal.getByLabel("Circuit").selectOption(circuitValue!);
      await lpModal.getByRole("button", { name: "Save" }).click();
      await expectModalHidden(lpModal);
    }

    const restartButton = page
      .getByTestId("bottom-banner")
      .getByRole("button", { name: "Restart" });
    await expect(restartButton).toBeVisible();
    await restart(CONFIG_FAST);
    await page.reload();

    await expect(page.getByTestId("loadpoint")).toHaveCount(2);
    await expect(page.getByTestId("circuits")).toContainText(
      [
        "Main",
        "1.0 / 10.0",
        "kW",
        "Carport 1",
        "1.0 kW",
        "Carport 2",
        "1.0 kW",
        "Child",
        "0.0 / 10.0",
        "A",
        "0.0",
        "kW",
      ].join("")
    );

    // editing the root keeps the published hierarchy intact before restart
    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "edit" }).first().click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("Main renamed");
    await circuitModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(circuitsModal);
    // root instance was replaced, its power is unknown until restart
    await expect(page.getByTestId("circuits")).toContainText(
      [
        "Main renamed",
        "0.0 / 10.0",
        "kW",
        "Carport 1",
        "1.0 kW",
        "Carport 2",
        "1.0 kW",
        "Child",
        "0.0 / 10.0",
        "A",
        "0.0",
        "kW",
      ].join("")
    );
  });

  test("broken user-defined", async ({ page }) => {
    await start(CONFIG_FAST);
    await page.goto("/#/config");

    const circuitsModal = page.getByTestId("circuits-modal");
    const circuitModal = page.getByTestId("circuit-modal");
    const fatal = page.getByTestId("fatal-error");

    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("House");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "User-defined circuit" });
    const editor = circuitModal.getByTestId("yaml-editor");
    await editorClear(editor);
    await editorPaste(editor, page, "getmaxpower:\n  source: invalid");
    await circuitModal.getByRole("button", { name: "Validate & save" }).click();
    await circuitModal.getByRole("button", { name: "Save anyway" }).click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(circuitsModal);

    await restart(CONFIG_FAST);
    await page.reload();
    await expect(fatal).toContainText("invalid plugin type: invalid");

    // repair
    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByText("House", { exact: true }).click();
    await expectModalVisible(circuitModal);
    await expect(editor).toContainText("source: invalid");
    await editorClear(editor);
    await editorPaste(editor, page, "maxpower: 10000");
    await circuitModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(circuitsModal);

    await restart(CONFIG_FAST);
    await page.reload();
    await expect(fatal).not.toBeVisible();
  });
});

// circuit modal > new dedicated meter modal
async function addCircuitMeter(circuitModal: Locator, meterModal: Locator) {
  await circuitModal.getByLabel("Meter Selection").selectOption({ label: "Dedicated meter" });
  await circuitModal.getByTestId("circuit-meter-change").click();
  await expectModalVisible(meterModal);
}

// circuit modal > save or close > circuits modal > close
async function closeCircuitModals(
  circuitModal: Locator,
  circuitsModal: Locator,
  action: "Save" | "Close"
) {
  await expectModalVisible(circuitModal);
  await circuitModal.getByRole("button", { name: action }).first().click();
  await expectModalHidden(circuitModal);
  await expectModalVisible(circuitsModal);
  await circuitsModal.getByRole("button", { name: "Close" }).last().click();
  await expectModalHidden(circuitsModal);
}

test.describe("circuit meter", async () => {
  test("disabled", async ({ page }) => {
    await start(CONFIG_FAST);
    await page.goto("/#/config");

    const circuitsCard = page.getByTestId("circuits");
    const circuitsModal = page.getByTestId("circuits-modal");
    const circuitModal = page.getByTestId("circuit-modal");
    const meterModal = page.getByTestId("meter-modal");

    await circuitsCard.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("Main");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "Static circuit" });
    await circuitModal.getByLabel("Maximum power").fill("10000");
    await addCircuitMeter(circuitModal, meterModal);
    await meterModal.getByLabel("Manufacturer").selectOption("Demo meter");
    await meterModal.getByLabel("Power").fill("2000");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);
    await closeCircuitModals(circuitModal, circuitsModal, "Save");

    // site loop needs a loadpoint
    const lpModal = await newChargingLoadpoint(page, "Carport");
    const circuitValue = await lpModal.getByRole("option", { name: "Main" }).getAttribute("value");
    await lpModal.getByLabel("Circuit").selectOption(circuitValue!);
    await lpModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(lpModal);

    await restart(CONFIG_FAST);
    await page.reload();
    await expect(page.getByTestId("fatal-error")).not.toBeVisible();
    await expect(circuitsCard).toContainText(
      ["Main", "2.0 / 10.0", "kW", "Carport", "1.0 kW"].join("")
    );

    await circuitsCard.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByText("Main", { exact: true }).click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByText("Demo meter", { exact: true }).click();
    await expectModalVisible(meterModal);
    page.once("dialog", (dialog) => dialog.accept());
    await meterModal.getByRole("button", { name: "Disable" }).click();
    await expectModalHidden(meterModal);
    await closeCircuitModals(circuitModal, circuitsModal, "Close");

    // behaves like no meter: loadpoint sum
    await restart(CONFIG_FAST);
    await page.reload();
    await expect(page.getByTestId("fatal-error")).not.toBeVisible();
    await expect(circuitsCard).toContainText(
      ["Main", "1.0 / 10.0", "kW", "Carport", "1.0 kW"].join("")
    );
  });

  test("broken", async ({ page }) => {
    await startSimulator();
    await start(CONFIG_FAST);
    await page.goto("/#/config");

    const circuitsCard = page.getByTestId("circuits");
    const circuitsModal = page.getByTestId("circuits-modal");
    const circuitModal = page.getByTestId("circuit-modal");
    const meterModal = page.getByTestId("meter-modal");
    const fatal = page.getByTestId("fatal-error");

    // unreachable host
    await circuitsCard.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("Main");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "Static circuit" });
    await circuitModal.getByLabel("Maximum power").fill("10000");
    await addCircuitMeter(circuitModal, meterModal);
    await meterModal.getByLabel("Manufacturer").selectOption("Shelly 1PM");
    await meterModal.getByLabel("IP address or hostname").fill("127.0.0.1:1");
    await meterModal.getByRole("button", { name: "Validate & save" }).click();
    await meterModal.getByRole("button", { name: "Save anyway" }).click();
    await expectModalHidden(meterModal);
    await closeCircuitModals(circuitModal, circuitsModal, "Save");

    await restart(CONFIG_FAST);
    await page.reload();
    await expect(fatal).toContainText("cannot create meter type 'shelly'");

    // repair: change config
    await circuitsCard.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByText("Main", { exact: true }).click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByText("Shelly 1PM", { exact: true }).click();
    await expectModalVisible(meterModal);
    await expect(meterModal.getByLabel("IP address or hostname")).toHaveValue("127.0.0.1:1");
    await meterModal.getByLabel("IP address or hostname").fill(simulatorHost());
    await meterModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(meterModal);
    await closeCircuitModals(circuitModal, circuitsModal, "Close");

    await restart(CONFIG_FAST);
    await page.reload();
    await expect(fatal).not.toBeVisible();

    // device offline
    await stopSimulator();
    await restart(CONFIG_FAST);
    await page.reload();
    await expect(fatal).toContainText("cannot create meter type 'shelly'");

    // repair: delete and create
    await circuitsCard.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByText("Main", { exact: true }).click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByText("Shelly 1PM", { exact: true }).click();
    await expectModalVisible(meterModal);
    await meterModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(meterModal);
    await expectModalVisible(circuitModal);
    await expect(circuitModal.getByLabel("Meter Selection")).toHaveValue("none");
    await addCircuitMeter(circuitModal, meterModal);
    await meterModal.getByLabel("Manufacturer").selectOption("Demo meter");
    await meterModal.getByLabel("Power").fill("1000");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);
    await closeCircuitModals(circuitModal, circuitsModal, "Save");

    await restart(CONFIG_FAST);
    await page.reload();
    await expect(fatal).not.toBeVisible();
  });
});

test.describe("circuit test result", async () => {
  test("shows configured limits", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    const circuitsModal = page.getByTestId("circuits-modal");
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();

    const circuitModal = page.getByTestId("circuit-modal");
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("House");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "Static circuit" });
    await circuitModal.getByLabel("Maximum current").fill("16");
    await circuitModal.getByLabel("Maximum power").fill("10000");
    await circuitModal.getByRole("link", { name: "validate" }).click();

    const testResult = circuitModal.getByTestId("test-result");
    await expect(testResult).toContainText("Status: successful");
  });

  test("user-defined yaml sample", async ({ page }) => {
    await start();
    await page.goto("/#/config");

    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    const circuitsModal = page.getByTestId("circuits-modal");
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();

    const circuitModal = page.getByTestId("circuit-modal");
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("House");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "User-defined circuit" });
    await expect(circuitModal.getByTestId("yaml-editor")).toContainText("maxcurrent: 63");
    await circuitModal.getByRole("link", { name: "validate" }).click();

    const testResult = circuitModal.getByTestId("test-result");
    await expect(testResult).toContainText("Status: successful");
    await circuitModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);

    // user-defined sub circuit: parent and meter are form fields, yaml keys are rejected
    await circuitsModal.getByRole("button", { name: "Add sub-circuit" }).click();
    await expectModalVisible(circuitModal);
    await expect(circuitModal.getByLabel("Parent circuit")).toHaveValue("House");
    await circuitModal.getByLabel("Title").fill("Garage");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "User-defined circuit" });
    const editor = circuitModal.getByTestId("yaml-editor");
    await expect(editor).toContainText("maxcurrent: 63");
    await editorClear(editor);
    await editorPaste(editor, page, "maxcurrent: 16\nparent: db:99");
    await circuitModal.getByRole("link", { name: "validate" }).click();
    await expect(testResult).toContainText("'parent' must not be set in yaml");
    await editorClear(editor);
    await editorPaste(editor, page, "maxcurrent: 16\nmeter: db:1");
    await circuitModal.getByRole("link", { name: "validate" }).click();
    await expect(testResult).toContainText("'meter' must not be set in yaml");
    await editorClear(editor);
    await editorPaste(editor, page, "maxcurrent: 16");
    await circuitModal.getByRole("link", { name: "validate" }).click();
    await expect(testResult).toContainText("Status: successful");
    await circuitModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(circuitModal);
    await expect(circuitsModal.getByTestId("circuit-node").first()).toContainText("House");
    await expect(circuitsModal.getByTestId("circuit-node").nth(1)).toContainText("Garage");

    // reopen: parent survives the round trip
    await circuitsModal.getByRole("button", { name: "edit" }).nth(1).click();
    await expectModalVisible(circuitModal);
    await expect(circuitModal.getByLabel("Title")).toHaveValue("Garage");
    await expect(circuitModal.getByLabel("Parent circuit")).toHaveValue("House");
  });
});

test.describe("circuit grid meter", async () => {
  test("no meter link on card", async ({ page }) => {
    await start(CONFIG_FAST, CONFIG_CIRCUIT_TREE);
    await page.goto("/#/config");

    const card = page.getByTestId("circuits");
    const circuitsModal = page.getByTestId("circuits-modal");
    const circuitModal = page.getByTestId("circuit-modal");
    const meterSelection = circuitModal.getByLabel("Meter Selection");
    const noMeter = card.getByRole("button", { name: "No meter" });

    await expect(card).toContainText("Home");
    await expect(noMeter).not.toBeVisible();

    await card.getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByText("Home", { exact: true }).click();
    await expectModalVisible(circuitModal);
    await meterSelection.selectOption({ label: "No meter" });
    await closeCircuitModals(circuitModal, circuitsModal, "Save");

    await noMeter.click();
    await expectModalVisible(circuitModal);
    await expect(meterSelection).toHaveValue("none");
    await closeCircuitModals(circuitModal, circuitsModal, "Close");
  });

  test("option availability, sub circuit, ref cleaned on delete", async ({ page }) => {
    await start(CONFIG_FAST);
    await page.goto("/#/config");

    const circuitsModal = page.getByTestId("circuits-modal");
    const circuitModal = page.getByTestId("circuit-modal");
    const meterModal = page.getByTestId("meter-modal");
    const meterSelection = circuitModal.getByLabel("Meter Selection");

    // no grid meter: option not offered
    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();
    await expectModalVisible(circuitModal);
    await expect(meterSelection.getByRole("option")).toHaveText(["No meter", "Dedicated meter"]);
    await circuitModal.getByRole("button", { name: "Close" }).first().click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(circuitsModal);

    await page.getByRole("button", { name: "Add grid meter" }).click();
    await expectModalVisible(meterModal);
    await meterModal.getByLabel("Manufacturer").selectOption("Demo meter");
    await meterModal.getByLabel("Power").fill("1000");
    await meterModal.getByRole("button", { name: "Save" }).click();
    await expectModalHidden(meterModal);

    // root circuit using grid meter
    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Add root circuit" }).click();
    await expectModalVisible(circuitModal);
    await circuitModal.getByLabel("Title").fill("House");
    await circuitModal
      .getByLabel("Circuit", { exact: true })
      .selectOption({ label: "Static circuit" });
    await circuitModal.getByLabel("Maximum power").fill("10000");
    await expect(meterSelection.getByRole("option")).toHaveText([
      "No meter",
      "Grid meter",
      "Dedicated meter",
    ]);
    await expect(meterSelection).toHaveValue("grid");
    await meterSelection.selectOption({ label: "No meter" });
    await expect(circuitModal.getByTestId("circuit-meter-selection")).toContainText(
      "Using a meter is highly recommended for the root circuit."
    );
    await meterSelection.selectOption({ label: "Grid meter" });
    await expect(circuitModal.getByTestId("circuit-meter-selection")).toContainText(
      "Uses the existing grid meter"
    );
    await circuitModal.getByRole("button", { name: "Validate & save" }).click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);

    // sub circuit: no meter selection, optional dedicated meter only
    await circuitsModal.getByRole("button", { name: "Add sub-circuit" }).click();
    await expectModalVisible(circuitModal);
    await expect(meterSelection).not.toBeVisible();
    await expect(
      circuitModal.getByRole("button", { name: "Add dedicated energy meter" })
    ).toBeVisible();
    await circuitModal.getByRole("button", { name: "Close" }).first().click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);

    // reopen root: grid meter selected
    await circuitsModal.getByRole("button", { name: "edit" }).first().click();
    await expectModalVisible(circuitModal);
    await expect(meterSelection).toHaveValue("grid");
    await circuitModal.getByRole("button", { name: "Close" }).first().click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(circuitsModal);

    // delete grid meter: circuit ref cleaned
    await page.getByTestId("grid").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(meterModal);
    await meterModal.getByRole("button", { name: "Delete" }).click();
    await expectModalHidden(meterModal);

    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "edit" }).first().click();
    await expectModalVisible(circuitModal);
    await expect(meterSelection).toHaveValue("none");
    await expect(meterSelection.getByRole("option")).toHaveText(["No meter", "Dedicated meter"]);
    await circuitModal.getByRole("button", { name: "Close" }).first().click();
    await expectModalHidden(circuitModal);
    await expectModalVisible(circuitsModal);
    await circuitsModal.getByRole("button", { name: "Close" }).last().click();
    await expectModalHidden(circuitsModal);

    await restart(CONFIG_FAST);
    await page.goto("/#/config");
    await page.getByTestId("circuits").getByRole("button", { name: "edit" }).click();
    await expectModalVisible(circuitsModal);
    await expect(circuitsModal.getByTestId("circuit-node").first()).toContainText("House");
  });
});
