import type {
  DeviceType,
  MODBUS_COMSET,
  MODBUS_TYPE,
  MeterTemplateUsage,
  ServiceValue,
} from "@/types/evcc";
import { ConfigType } from "@/types/evcc";
import { isAxiosError } from "axios";
import api from "@/api";
import { extractPlaceholders, replacePlaceholders } from "@/utils/placeholder";

// config write needs the admin password (script plugin)
export const ADMIN_PASSWORD_REQUIRED = 428;

const allowAdminPasswordRequired = (status: number) =>
  (status >= 200 && status < 300) || status === ADMIN_PASSWORD_REQUIRED;

function adminPasswordHeader(adminPassword = ""): Record<string, string> {
  return adminPassword ? { "X-Admin-Password": adminPassword } : {};
}

export type Product = {
  group: string;
  name: string;
  template: string;
  link?: string;
};

export type Template = {
  Deprecated?: boolean;
  Params: TemplateParam[];
  Protocols?: string[];
  Link?: string;
  Auth?: {
    type: string;
    params?: string[];
  };
  Requirements: {
    Description: string;
    EVCC?: string[];
  };
};

export type TemplateParamUsage =
  | "vehicle"
  | "battery"
  | "grid"
  | "pv"
  | "charger"
  | "aux"
  | "ext"
  | "curtailer";

// mirrors util/templates/paramtype.go
export type TemplateParamType =
  | "String"
  | "Bool"
  | "Choice"
  | "ChargeModes"
  | "Duration"
  | "Float"
  | "Int"
  | "List"
  | "Zones"
  | "PricePerKWh"
  | "Device";

export type TemplateParam = {
  Name: string;
  Required: boolean;
  Advanced: boolean;
  Deprecated: boolean;
  Readonly?: boolean; // display-only service value, never sent to the backend
  Default?: string | number | boolean;
  Type?: TemplateParamType;
  Choice?: string[];
  Service?: string;
  Fallback?: boolean; // empty value is read from the device, service provides the same value
  Requires?: string[]; // required params for reading the value from the device
  Usages?: TemplateParamUsage[];
  Class?: DeviceType;
  Usage?: string; // context the nested device modal opens with, e.g. "heating"
};

// value is only set while the field still holds what the service returned
export interface AutoFilled {
  request: string;
  value?: string;
}

export type ParamService = {
  name: string;
  service: string;
  url: (values: Record<string, unknown>) => string;
};

export type ModbusCapability = "rs485" | "tcpip" | "udp" | "udpmbap";

export type ModbusParam = TemplateParam & {
  ID?: string;
  Comset?: MODBUS_COMSET;
  Baudrate?: number;
  Port?: number;
};

export type DeviceFieldValue = string | number | boolean | object | null | undefined;

export type DeviceValues = {
  type: ConfigType;
  icon?: string;
  deviceProduct?: string;
  yaml?: string;
  template: string | null;
  deviceTitle?: string;
  deviceIcon?: string;
  deviceDisable?: boolean;
  usage?: MeterTemplateUsage;
  heating?: boolean;
  integrateddevice?: boolean;
  stationid?: string;
  modbus?: MODBUS_TYPE;
  id?: string | number;
  host?: string;
  port?: string | number;
  device?: string;
  baudrate?: string | number;
  comset?: string;
  delay?: string | number;
  timeout?: string | number;
  tls?: boolean;
  insecure?: boolean;
  clientcert?: string;
  clientkey?: string;
  [key: string]: DeviceFieldValue;
};

export type ApiData = {
  type?: ConfigType;
  icon?: string;
  usage?: MeterTemplateUsage;
  title?: string;
  priority?: number;
  identifiers?: string[];
  template?: string | null;
  [key: string]: unknown;
};

export type AuthCheckResponse = {
  success: boolean;
  error?: string;
  authId?: string;
};

export function handleError(e: unknown, msg: string) {
  console.error(e);
  let message = msg;
  const error = isAxiosError<{ error?: string }>(e) ? e.response?.data?.error : undefined;
  if (error) message += `: ${error}`;
  alert(message);
}

// only displayed params: hidden ones must not end up in the stored config
export function applyDefaultsFromTemplate(
  params: TemplateParam[],
  values: Record<string, unknown>
) {
  params.forEach((p) => {
    if (p.Type === "Bool") {
      // template defaults are strings, and configs stored before bool params
      // became real booleans hold "true"/"false" - the form model uses booleans
      const v = values[p.Name] === undefined ? p.Default : values[p.Name];
      values[p.Name] = v === true || v === "true";
    } else if (p.Fallback) {
      // zero means unset, keep empty to show the device value as placeholder
      if (Number(values[p.Name]) === 0) delete values[p.Name];
    } else if (p.Default && !values[p.Name]) {
      values[p.Name] = p.Default;
    }
  });
}

export function customChargerName(type: ConfigType, isHeating: boolean) {
  if (!type) {
    return "config.general.customOption";
  }
  const prefix = "config.charger.type.";
  const suffix = isHeating ? ".heating" : ".charging";
  if (type === ConfigType.Custom) {
    return `${prefix}custom${suffix}`;
  }
  return `${prefix}${type}`;
}

// flattenDeviceConfig converts a GET /config/devices/:class/:id response
// into the flat shape expected by POST/PUT/test (id and name are dropped).
//
// GET (config = device-specific):
//   {
//     id: 26,
//     name: "db:26",
//     type: "template",
//     deviceTitle: "Espresso",
//     device__: "..",
//     config: {
//       template: "tasmota",
//       host: "192.168.1.2"
//     }
//   }
//
// PUT|POST|test (flat):
//   {
//     type: "template",
//     deviceTitle: "Espresso",
//     device__: "..",
//     template: "tasmota",
//     host: "192.168.1.2"
//   }
//
// TODO: align GET and PUT shapes — always nest device-specific values under
// `config` and drop the artificial `device` prefix (deviceTitle → title, ...)
// matching db structure. Once the API is symmetric this helper goes away.
export function flattenDeviceConfig(
  dev: Record<string, unknown> & { config?: Record<string, unknown> }
): Record<string, unknown> {
  const { id, name, config, ...rest } = dev;
  const flat = { ...config, ...rest };
  // title/icon are extracted from yaml on GET for display only; writing them
  // back is rejected ("cannot mix yaml and other")
  if (flat["yaml"]) {
    delete flat["title"];
    delete flat["icon"];
  }
  return flat;
}

// retry is called with seconds if the service announces more values
export async function loadServiceValues(path: string, retry?: (seconds: number) => void) {
  try {
    const response = await api.get(`/config/service/${path}`, {
      validateStatus: (status) => status >= 200 && status < 500,
    });
    const retryAfter = Number(response.headers["retry-after"]);
    if (retryAfter > 0) retry?.(retryAfter);
    // 4xx bodies (e.g. a 404 for a path with an empty optional param) are not suggestions
    return Array.isArray(response.data) ? (response.data as ServiceValue[]) : [];
  } catch {
    return [];
  }
}

// candidates for auto-fill: plain values, or options that match and are not used elsewhere
export const serviceDefaults = (values: ServiceValue[] = []): string[] =>
  values
    .filter((v) => typeof v === "string" || (v.match && !v.used))
    .map((v) => (typeof v === "string" ? v : v.value));

// Expand {modbus} to actual connection params based on values
const expandModbus = (service: string, values: Record<string, unknown>): string => {
  if (!service.includes("{modbus}")) return service;

  if (values["device"]) {
    return service.replace(
      "{modbus}",
      "device={device}&baudrate={baudrate}&comset={comset}&id={id}"
    );
  }
  if (values["host"]) {
    return service.replace("{modbus}", "uri={host}:{port}&id={id}");
  }
  return service;
};

export const createServiceEndpoints = (params: TemplateParam[]): ParamService[] => {
  return params
    .map((param) => {
      if (!param.Service) {
        return null;
      }
      // empty optional params (e.g. user/password) must not block the fetch
      const optional = extractPlaceholders(param.Service).filter((name) =>
        params.some((p) => p.Name === name && name !== "modbus" && !p.Required)
      );
      const stringValues = (values: Record<string, unknown>): Record<string, string> =>
        Object.entries(values).reduce(
          (acc, [key, val]) => {
            if (val !== undefined && val !== null && val !== "" && key !== "modbus")
              acc[key] = String(val);
            return acc;
          },
          Object.fromEntries(optional.map((name) => [name, ""])) as Record<string, string>
        );

      return {
        name: param.Name,
        service: param.Service,
        url: (values: Record<string, unknown>) =>
          replacePlaceholders(expandModbus(param.Service!, values), stringValues(values)),
      } as ParamService;
    })
    .filter((endpoint): endpoint is ParamService => endpoint !== null);
};

// the field of the selected modbus connection is filled, either one if none is selected
const hasConnection = (values: Record<string, unknown>): boolean => {
  switch (values["modbus"]) {
    case undefined:
    case "":
      return !!(values["host"] || values["device"]);
    case "rs485serial":
      return !!values["device"];
    default:
      return !!values["host"];
  }
};

// all params needed for reading the plugin default are filled
export const hasRequired = (param: TemplateParam, values: Record<string, unknown>): boolean =>
  (param.Requires || []).every((name) =>
    name === "modbus" ? hasConnection(values) : values[name]
  );

// reads the plugin default of a param from the device
async function loadParamDefault(deviceType: DeviceType, name: string, values: DeviceValues) {
  try {
    const { data } = await api.post(`config/default/${deviceType}/${name}`, values, {
      validateStatus: (status) => status >= 200 && status < 500,
    });
    return Array.isArray(data) ? (data as ServiceValue[]) : [];
  } catch {
    return [];
  }
}

export const fetchServiceValues = async (
  deviceType: DeviceType,
  templateParams: TemplateParam[],
  values: DeviceValues,
  retry?: (name: string, seconds: number) => void
): Promise<Record<string, ServiceValue[]>> => {
  const endpoints = createServiceEndpoints(templateParams);
  const result: Record<string, ServiceValue[]> = {};

  const defaults = templateParams.filter((p) => p.Fallback && !p.Service && hasRequired(p, values));

  await Promise.all([
    ...defaults.map(async ({ Name }) => {
      result[Name] = await loadParamDefault(deviceType, Name, values);
    }),
    ...endpoints.map(async (endpoint) => {
      const url = endpoint.url(values);
      if (extractPlaceholders(url).length > 0) {
        // missing values, not all placeholders are filled
        return;
      }
      const data = await loadServiceValues(url, (seconds) => retry?.(endpoint.name, seconds));
      if (data) {
        result[endpoint.name] = data;
      }
    }),
  ]);

  return result;
};

export function createDeviceUtils(deviceType: DeviceType) {
  function test(id: number | undefined, data: ApiData, adminPassword = "") {
    let url = `config/test/${deviceType}`;
    if (id !== undefined) {
      url += `/merge/${id}`;
    }
    const opts = {
      headers: adminPasswordHeader(adminPassword),
      validateStatus: allowAdminPasswordRequired,
    };
    return api.post(url, data, opts);
  }

  function update(id: number, data: ApiData, force = false, adminPassword = "") {
    const opts = {
      headers: adminPasswordHeader(adminPassword),
      validateStatus: allowAdminPasswordRequired,
      params: { force },
    };
    return api.put(`config/devices/${deviceType}/${id}`, data, opts);
  }

  function remove(id: number) {
    return api.delete(`config/devices/${deviceType}/${id}`);
  }

  // disable flips the disable flag by re-PUTing the existing config.
  // force=true so a broken device can still be toggled.
  async function disable(id: number, disable: boolean) {
    const dev = (await api.get(`config/devices/${deviceType}/${id}`)).data;
    const body = { ...flattenDeviceConfig(dev), deviceDisable: disable };
    return api.put(`config/devices/${deviceType}/${id}`, body, { params: { force: true } });
  }

  async function load(id: number) {
    const response = await api.get(`config/devices/${deviceType}/${id}`);
    return response.data;
  }

  function create(data: ApiData, force = false, adminPassword = "") {
    const opts = {
      headers: adminPasswordHeader(adminPassword),
      validateStatus: allowAdminPasswordRequired,
      params: { force },
    };
    return api.post(`config/devices/${deviceType}`, data, opts);
  }

  async function loadProducts(lang?: string, usage?: string) {
    const params: Record<string, string | undefined> = { lang };
    if (usage) {
      params["usage"] = usage;
    }
    const response = await api.get(`config/products/${deviceType}`, { params });
    return response.data;
  }

  async function loadTemplate(templateName: string, lang?: string) {
    if (!templateName) return null;

    const opts = {
      params: {
        lang,
        name: templateName,
      },
    };
    const response = await api.get(`config/templates/${deviceType}`, opts);
    return response.data;
  }

  async function checkAuth(
    type: string,
    values: Record<string, unknown>,
    id?: number
  ): Promise<AuthCheckResponse> {
    const body = { type, ...values };
    let url = `config/auth`;
    if (id !== undefined) {
      url += `/${deviceType}/merge/${id}`;
    }
    try {
      const { status, data = {} } = await api.post(url, body, {
        validateStatus: (status) => [204, 400].includes(status),
      });
      // already set up
      if (status === 204) {
        return { success: true };
      }
      // auth error, user has to perform login
      if (status === 400) {
        return { success: false, error: data?.error, authId: data?.loginRequired };
      }
    } catch (error) {
      return { success: false, error: error instanceof Error ? error.message : String(error) };
    }
    return { success: false, error: "unexpected error" };
  }

  return {
    test,
    update,
    remove,
    disable,
    load,
    create,
    loadProducts,
    loadTemplate,
    loadServiceValues,
    checkAuth,
  };
}
