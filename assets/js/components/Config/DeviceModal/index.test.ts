import { describe, expect, it } from "vite-plus/test";
import {
  applyDefaultsFromTemplate,
  createServiceEndpoints,
  hasRequired,
  type TemplateParam,
} from "./index";

const buildParam = (name: string, service?: string, required = false): TemplateParam => ({
  Name: name,
  Required: required,
  Advanced: false,
  Deprecated: false,
  Service: service,
});

describe("createServiceEndpoints", () => {
  it("skips params without service", () => {
    const params = [buildParam("home", "homes"), buildParam("power", "homes/{home}/sensors")];
    const endpoints = createServiceEndpoints(params);
    expect(endpoints.map((endpoint) => endpoint.name)).toEqual(["home", "power"]);
  });

  it("replaces single placeholder", () => {
    const params = [buildParam("home", "homes", true), buildParam("power", "homes/{home}/sensors")];
    const endpoints = createServiceEndpoints(params);
    const homeEndpoint = endpoints.find(({ name }) => name === "home")!;
    const powerEndpoint = endpoints.find(({ name }) => name === "power")!;
    expect(homeEndpoint.url({})).toBe("homes");
    expect(powerEndpoint.url({ home: "main" })).toBe("homes/main/sensors");
    expect(powerEndpoint.url({ home: "with space" })).toBe("homes/with%20space/sensors");
    expect(powerEndpoint.url({} as Record<string, string>)).toBe("homes/{home}/sensors");
  });

  it("replaces multiple placeholders", () => {
    const params = [
      buildParam("home", "homes"),
      buildParam("sensor", "homes/{home}/sensors/{sensor}"),
    ];
    const endpoints = createServiceEndpoints(params);
    const sensorEndpoint = endpoints.find(({ name }) => name === "sensor")!;
    expect(sensorEndpoint.url({ home: "hq", sensor: "battery" })).toBe("homes/hq/sensors/battery");
  });

  it("encodes replacements", () => {
    const params = [buildParam("token", "homes/{home}/sensors/{sensor}?token={token}", true)];
    const endpoints = createServiceEndpoints(params);
    const tokenEndpoint = endpoints[0]!;
    expect(tokenEndpoint.url({ home: "hq", sensor: "bat/tery", token: "a+b c" })).toBe(
      "homes/hq/sensors/bat%2Ftery?token=a%2Bb%20c"
    );
    expect(tokenEndpoint.url({} as Record<string, string>)).toBe(
      "homes/{home}/sensors/{sensor}?token={token}"
    );
  });

  it("expands {modbus} for TCP/IP", () => {
    const params = [buildParam("param", "service?address=100&{modbus}")];
    const endpoints = createServiceEndpoints(params);

    expect(endpoints[0]!.url({ host: "192.168.1.1", port: "502", id: "1" })).toBe(
      "service?address=100&uri=192.168.1.1:502&id=1"
    );
  });

  it("expands {modbus} for serial", () => {
    const params = [buildParam("param", "service?address=100&{modbus}")];
    const endpoints = createServiceEndpoints(params);

    expect(
      endpoints[0]!.url({ device: "/dev/ttyUSB0", baudrate: "9600", comset: "8N1", id: "1" })
    ).toBe("service?address=100&device=%2Fdev%2FttyUSB0&baudrate=9600&comset=8N1&id=1");
  });

  it("leaves {modbus} unexpanded when connection missing", () => {
    const params = [buildParam("param", "service?address=100&{modbus}")];
    const endpoints = createServiceEndpoints(params);

    expect(endpoints[0]!.url({})).toBe("service?address=100&{modbus}");
  });

  it("prefers device over host when both present", () => {
    const params = [buildParam("param", "service?{modbus}")];
    const endpoints = createServiceEndpoints(params);

    expect(
      endpoints[0]!.url({
        device: "/dev/ttyUSB0",
        baudrate: "9600",
        comset: "8N1",
        host: "192.168.1.1",
        port: "502",
        id: "1",
      })
    ).toBe("service?device=%2Fdev%2FttyUSB0&baudrate=9600&comset=8N1&id=1");
  });

  it("treats empty strings as missing values", () => {
    const params = [buildParam("sensor", "homes/{home}/sensors")];
    const endpoints = createServiceEndpoints(params);

    // Empty string should be treated as missing, leaving placeholder
    expect(endpoints[0]!.url({ home: "" })).toBe("homes/{home}/sensors");
    // Non-empty value should replace placeholder
    expect(endpoints[0]!.url({ home: "main" })).toBe("homes/main/sensors");
  });

  it("fills empty optional params, required ones keep blocking", () => {
    const params = [
      buildParam("host", undefined, true),
      buildParam("user"),
      buildParam("password"),
      buildParam("channel", "shelly/channels?uri={host}&user={user}&password={password}"),
    ];
    const endpoints = createServiceEndpoints(params);
    const channel = endpoints.find(({ name }) => name === "channel")!;

    expect(channel.url({ host: "shelly" })).toBe("shelly/channels?uri=shelly&user=&password=");
    expect(channel.url({ host: "shelly", user: "admin", password: "" })).toBe(
      "shelly/channels?uri=shelly&user=admin&password="
    );
    expect(channel.url({ user: "admin" })).toBe("shelly/channels?uri={host}&user=admin&password=");
  });
});

describe("hasRequired", () => {
  it("waits for connection and referenced params", () => {
    const param = { Name: "maxacpower", Requires: ["modbus", "key"] } as TemplateParam;
    expect(hasRequired(param, { modbus: "tcpip", key: "foo" })).toBe(false);
    expect(hasRequired(param, { host: "foo" })).toBe(false);
    expect(hasRequired(param, { host: "foo", key: "foo" })).toBe(true);
    expect(hasRequired(param, { device: "/dev/foo", key: "foo" })).toBe(true);
  });

  it("waits for the field of the selected connection", () => {
    const param = { Name: "maxacpower", Requires: ["modbus"] } as TemplateParam;
    expect(hasRequired(param, { modbus: "rs485serial", host: "foo" })).toBe(false);
    expect(hasRequired(param, { modbus: "rs485serial", device: "/dev/foo" })).toBe(true);
    expect(hasRequired(param, { modbus: "rs485tcpip", device: "/dev/foo" })).toBe(false);
    expect(hasRequired(param, { modbus: "tcpip", host: "foo" })).toBe(true);
  });

  it("does not wait without requirements", () => {
    expect(hasRequired({ Name: "maxacpower" } as TemplateParam, {})).toBe(true);
  });
});

describe("applyDefaultsFromTemplate", () => {
  it("coerces string defaults of Bool params to booleans", () => {
    const params: TemplateParam[] = [
      { ...buildParam("measurements"), Type: "Bool", Default: "false" },
      { ...buildParam("enabled"), Type: "Bool", Default: "true" },
    ];
    const values: Record<string, any> = {};
    applyDefaultsFromTemplate(params, values as any);
    expect(values["measurements"]).toBe(false);
    expect(values["enabled"]).toBe(true);
  });

  it("initializes Bool params without default to false", () => {
    const params: TemplateParam[] = [{ ...buildParam("flag"), Type: "Bool" }];
    const values: Record<string, any> = {};
    applyDefaultsFromTemplate(params, values as any);
    expect(values["flag"]).toBe(false);
  });

  it("keeps an explicitly stored false against a true default", () => {
    const params: TemplateParam[] = [
      { ...buildParam("phases1p3p"), Type: "Bool", Default: "true" },
    ];
    const values: Record<string, any> = { phases1p3p: false };
    applyDefaultsFromTemplate(params, values as any);
    expect(values["phases1p3p"]).toBe(false);
  });

  it("coerces stored string values of Bool params to booleans", () => {
    const params: TemplateParam[] = [
      { ...buildParam("phases1p3p"), Type: "Bool", Default: "true" },
      { ...buildParam("heating"), Type: "Bool" },
    ];
    const values: Record<string, any> = { phases1p3p: "false", heating: "true" };
    applyDefaultsFromTemplate(params, values as any);
    expect(values["phases1p3p"]).toBe(false);
    expect(values["heating"]).toBe(true);
  });

  it("applies plain defaults for other params", () => {
    const params = [{ ...buildParam("device_id"), Default: "0" }];
    const values: Record<string, any> = {};
    applyDefaultsFromTemplate(params, values as any);
    expect(values["device_id"]).toBe("0");
  });

  it("keeps fallback params empty instead of zero", () => {
    const params = [{ Name: "maxacpower", Default: "0", Fallback: true }] as TemplateParam[];
    for (const [value, expected] of [
      [undefined, undefined],
      [0, undefined],
      ["0", undefined],
      [5000, 5000],
    ]) {
      const values: Record<string, any> = { maxacpower: value };
      applyDefaultsFromTemplate(params, values as any);
      expect(values["maxacpower"]).toBe(expected);
    }
  });

  it("keeps fallback params empty instead of the default", () => {
    const params = [{ Name: "maxsoc", Default: "100", Fallback: true }] as TemplateParam[];
    for (const [value, expected] of [
      [undefined, undefined],
      [100, undefined],
      ["100", undefined],
      [90, 90],
    ]) {
      const values: Record<string, any> = { maxsoc: value };
      applyDefaultsFromTemplate(params, values as any);
      expect(values["maxsoc"]).toBe(expected);
    }
  });
});
