import { test, expect } from "@playwright/test";
import { start, stop, baseUrl } from "./evcc";
import { expectModalVisible } from "./utils";

test.use({ baseURL: baseUrl() });

test.afterEach(async () => {
  await stop();
});

test.describe("ocpp forwarder", () => {
  test("legacy rules get a role", async ({ page }) => {
    await start(undefined, "ocppforwarder-legacy.sql");
    await page.goto("/#/config");
    await page.getByTestId("ocpp").getByRole("button", { name: "edit" }).click();
    const ocppModal = page.getByTestId("ocpp-modal");
    await expectModalVisible(ocppModal);

    // the former readOnly flag became the authorize role
    const readOnly = ocppModal.getByTestId("ocpp-station").filter({ hasText: "legacy-readonly" });
    await expect(readOnly.getByTestId("ocpp-forwarding")).toContainText("localhost:1");
    await expect(readOnly.getByTestId("ocpp-forwarding")).toContainText("Authorize");

    const control = ocppModal.getByTestId("ocpp-station").filter({ hasText: "legacy-control" });
    await expect(control.getByTestId("ocpp-forwarding")).toContainText("localhost:2");
    await expect(control.getByTestId("ocpp-forwarding")).toContainText("Control");

    await readOnly.getByTestId("ocpp-forwarding").click();
    const forwarderModal = page.getByTestId("ocppforwarder-modal");
    await expectModalVisible(forwarderModal);
    await expect(forwarderModal.getByLabel("Access")).toHaveValue("authorize");
    await expect(forwarderModal.getByLabel("Upstream server URL")).toHaveValue(
      "ws://localhost:1/ocpp"
    );
    await expect(forwarderModal.getByLabel("Block commands from the upstream server")).toHaveCount(
      0
    );
  });
});
