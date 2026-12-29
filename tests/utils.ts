import { expect, type Page, type Locator, type Request } from "@playwright/test";

export async function openMoreMenu(page: Page): Promise<Locator> {
  const moreButton = page.getByTestId("tab-more");
  await expect(moreButton).toBeVisible();
  await moreButton.click();
  return moreButton;
}

export async function expectModalVisible(modal: Locator): Promise<void> {
  await expect(modal).toBeVisible();
  await expect(modal).toHaveAttribute("aria-hidden", "false");
}

export async function expectModalHidden(modal: Locator): Promise<void> {
  await expect(modal).not.toBeVisible();
  await expect(modal).toHaveAttribute("aria-hidden", "true");
}

// Holds the first matching request back until release() is called, which resolves once it is answered.
export async function holdRequest(page: Page, method: string, path: RegExp) {
  let request: Request | undefined;
  let open = () => {};
  let hit = () => {};
  const gate = new Promise<void>((resolve) => (open = resolve));
  const arrived = new Promise<void>((resolve) => (hit = resolve));
  await page.route("**/api/**", async (route) => {
    const req = route.request();
    if (!request && req.method() === method && path.test(new URL(req.url()).pathname)) {
      request = req;
      hit();
      await gate;
    }
    await route.fallback();
  });
  return {
    arrived,
    async release() {
      const finished = page.waitForEvent("requestfinished", (req) => req === request);
      open();
      await finished;
    },
  };
}

export async function skipOnboarding(page: Page): Promise<void> {
  const wizard = page.getByTestId("onboarding-modal");
  await expectModalVisible(wizard);
  await wizard.getByRole("button", { name: "Get started" }).click();
  await wizard.getByRole("button", { name: "Continue" }).click();
  await wizard.getByRole("button", { name: "Skip setup" }).click();
  await expectModalHidden(wizard);
}

export async function editorClear(editor: Locator): Promise<void> {
  const content = editor.locator(".cm-content");
  // wait for the async content load, otherwise clearing races the arriving text
  await expect(content).not.toHaveText("");
  await content.click();
  await editor.page().keyboard.press("ControlOrMeta+KeyA");
  await editor.page().keyboard.press("Backspace");
  await expect(content, "editor should be empty after clearing").toHaveText("");
}

export async function editorPaste(editor: Locator, page: Page, text: string): Promise<void> {
  await editor.locator(".cm-content").click();
  await page.evaluate((text) => navigator.clipboard.writeText(text), text);
  await page.keyboard.press("ControlOrMeta+KeyV");
}

export enum LoadpointType {
  Charging = "charging",
  Heating = "heating",
}

export enum ChargerStatus {
  Disconnected = "A",
  Connected = "B",
  Charging = "C",
}

export async function addDemoCharger(
  page: Page,
  type: LoadpointType = LoadpointType.Charging,
  status?: ChargerStatus
): Promise<void> {
  const lpModal = page.getByTestId("loadpoint-modal");
  await lpModal
    .getByRole("button", {
      name: type === LoadpointType.Heating ? "Add heating device" : "Add charger",
    })
    .click();

  const modal = page.getByTestId("charger-modal");
  await expectModalVisible(modal);
  await modal
    .getByLabel("Manufacturer")
    .selectOption(type === LoadpointType.Heating ? "Demo heat pump" : "Demo charger");
  if (status) {
    await modal.getByLabel("Charge status").selectOption(status);
  }
  await modal.getByRole("button", { name: "Save" }).click();
  await expectModalHidden(modal);
  await expectModalVisible(lpModal);
}

export async function addDemoMeter(page: Page, power = "0"): Promise<void> {
  const lpModal = page.getByTestId("loadpoint-modal");
  await lpModal.getByRole("link", { name: "Advanced configuration" }).click();
  await lpModal.getByRole("button", { name: "Add meter" }).click();

  const modal = page.getByTestId("meter-modal");
  await expectModalVisible(modal);
  await modal.getByLabel("Manufacturer").selectOption("Demo meter");
  await modal.getByLabel("Power").fill(power);
  await modal.getByRole("button", { name: "Save" }).click();
  await expectModalHidden(modal);
  await expectModalVisible(lpModal);
}

export async function addVehicle(page: Page, title: string): Promise<void> {
  await page.getByRole("button", { name: "Add vehicle" }).click();
  const modal = page.getByTestId("vehicle-modal");
  await expectModalVisible(modal);
  await modal.getByLabel("Manufacturer").selectOption("Generic vehicle (without API)");
  await modal.getByLabel("Title").fill(title);
  await modal.getByRole("button", { name: "Validate & save" }).click();
  await expectModalHidden(modal);
}

export async function newLoadpoint(
  page: Page,
  title: string,
  type: LoadpointType = LoadpointType.Charging
): Promise<void> {
  const lpModal = page.getByTestId("loadpoint-modal");
  await page.getByRole("button", { name: "Add charging point or heater" }).click();
  await expectModalVisible(lpModal);
  await lpModal
    .getByRole("button", {
      name: type === LoadpointType.Heating ? "Add heater" : "Add charging point",
    })
    .click();
  await lpModal.getByLabel("Title").fill(title);
}

export async function finishLoadpoint(page: Page): Promise<void> {
  const lpModal = page.getByTestId("loadpoint-modal");
  await lpModal.getByRole("button", { name: "Continue" }).click();
  await expectModalHidden(lpModal);
}

export async function dragElement(
  page: Page,
  sourceElement: Locator,
  targetElement: Locator
): Promise<void> {
  // hover() waits for animations to settle before grabbing the source —
  // avoids stale coordinates during the modal slide-in.
  await sourceElement.getByTestId("drag-handle").hover();
  await page.mouse.down();

  const targetBox = await targetElement.boundingBox();
  if (!targetBox) throw new Error("dragElement: target has no bounding box");
  await page.mouse.move(targetBox.x + targetBox.width / 2, targetBox.y + targetBox.height / 2, {
    steps: 10,
  });
  await page.mouse.up();
}

export async function expectDatalistOptions(input: Locator, expected: string[]): Promise<void> {
  // list attribute and datalist render together, wait for it before reading the options
  if (expected.length > 0) {
    await expect(input).toHaveAttribute("list");
  } else {
    await expect(input).not.toHaveAttribute("list");
  }
  const options = await input.evaluate((element: HTMLInputElement) => {
    const datalistId = element.getAttribute("list");
    if (!datalistId) return [];
    const datalist = document.getElementById(datalistId);
    return Array.from(datalist?.querySelectorAll("option") || []).map((opt) => opt.value);
  });
  expect(options).toEqual(expected);
}

type AppState = {
  evccAppCapabilities: string[];
  __appEvent: unknown;
  ReactNativeWebView: { postMessage: (m: string) => void };
};

export async function enableExperimental(page: Page): Promise<void> {
  await page
    .getByTestId("generalconfig-experimental")
    .getByRole("button", { name: "edit" })
    .click();
  const modal = page.getByTestId("experimental-modal");
  await expectModalVisible(modal);
  await modal.getByLabel("Enable experimental features.").click();
  await modal.getByRole("button", { name: "Close" }).click();
  await expectModalHidden(modal);
}

export async function enableAppContext(page: Page): Promise<void> {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "userAgent", {
      value: "evcc/playwright",
      configurable: true,
    });
    const w = window as unknown as AppState;
    w.evccAppCapabilities = ["download"];
    w.__appEvent = undefined;
    w.ReactNativeWebView = {
      postMessage: (msg: string) => {
        w.__appEvent = JSON.parse(msg);
      },
    };
  });
}

export async function expectAppEvent(page: Page): Promise<unknown> {
  await expect
    .poll(async () => page.evaluate(() => (window as unknown as AppState).__appEvent !== undefined))
    .toBe(true);
  return page.evaluate(() => (window as unknown as AppState).__appEvent);
}

// Holds the first matching responses (count) back from the page until release() is called.
export async function holdResponse(page: Page, method: string, path: RegExp, count = 1) {
  let held = 0;
  let open = () => {};
  let hit = () => {};
  let done = () => {};
  const gate = new Promise<void>((resolve) => (open = resolve));
  const arrived = new Promise<void>((resolve) => (hit = resolve));
  const delivered = new Promise<void>((resolve) => (done = resolve));
  await page.route("**/api/**", async (route) => {
    const req = route.request();
    if (held === count || req.method() !== method || !path.test(new URL(req.url()).pathname)) {
      return route.fallback();
    }
    held++;
    const response = await route.fetch();
    hit();
    await gate;
    await route.fulfill({ response });
    await req.response();
    done();
  });
  return {
    arrived,
    release() {
      open();
      return delivered;
    },
  };
}
