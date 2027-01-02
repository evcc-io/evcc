import axios, { type AxiosResponse } from "axios";
import { interruptWithLogin } from "./components/Auth/auth";
import restart from "./restart";
import { encodeHeaderValue } from "./utils/header";

const { protocol, hostname, port, pathname } = window.location;

const base = protocol + "//" + hostname + (port ? ":" + port : "") + pathname;

// override the way axios serializes arrays in query parameters (a=1&a=2&a=3 instead of a[]=1&a[]=2&a[]=3)
function customParamsSerializer(params: { [key: string]: unknown }) {
  return Object.keys(params)
    .filter((key) => params[key] !== null)
    .map((key) => {
      const value = params[key];
      if (Array.isArray(value)) {
        return value.map((v) => `${encodeURIComponent(key)}=${encodeURIComponent(v)}`).join("&");
      }
      return `${encodeURIComponent(key)}=${encodeURIComponent(String(value))}`;
    })
    .join("&");
}

// general api client
const api = axios.create({
  baseURL: base + "api/",
  headers: {
    Accept: "application/json",
  },
  paramsSerializer: customParamsSerializer,
});

const errorInterceptor = (error: unknown) => {
  const axiosError = axios.isAxiosError<{ error?: string }>(error) ? error : undefined;
  const status = axiosError?.response?.status;
  // backend is expected to be unreachable during restart, don't alert
  if (restart.restarting) {
    return Promise.reject(error);
  }

  // proxy/tunnel errors, backend unreachable, no toast
  if (status !== undefined && [502, 503, 504].includes(status)) {
    return Promise.reject(error);
  }

  // handle unauthorized errors
  if (status === 401) {
    interruptWithLogin();
    return Promise.reject(error);
  }

  const message = [`${error instanceof Error ? error.message : String(error)}.`];
  if (axiosError?.response?.data?.error) {
    message.push(`${axiosError.response.data.error}.`);
  }
  if (axiosError?.config) {
    const { baseURL, url, method } = axiosError.config;
    const fullUrl = axiosError.request?.responseURL || `${baseURL}${url}`;
    message.push(`${method?.toUpperCase() || "GET"} ${fullUrl}`);
  }
  window.app.raise({ message });
  return Promise.reject(error);
};
api.interceptors.response.use((response) => response, errorInterceptor);
api.interceptors.request.use((config) => {
  for (const name of ["X-Admin-Password", "X-Backup-Password"]) {
    const value = config.headers.get(name);
    if (typeof value === "string") config.headers.set(name, encodeHeaderValue(value));
  }
  return config;
});

export default api;

// api client for calling non `/api` prefixed routes (e.g. auth provider)
export const baseApi = axios.create({
  baseURL: base,
});
baseApi.interceptors.response.use((response) => response, errorInterceptor);

export const i18n = axios.create({
  baseURL: base + "i18n/",
  headers: {
    Accept: "application/json",
  },
});

export const allowClientError = {
  validateStatus(status: number) {
    return status >= 200 && status < 500;
  },
};

export function downloadFile(res: AxiosResponse) {
  if (res.status === 200) {
    const blob = new Blob([res.data]);
    const url = window.URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;

    // Try to get filename from Content-Disposition header
    let filename = "evcc.txt";
    const disposition = res.headers["content-disposition"];
    if (disposition && disposition.indexOf("filename=") !== -1) {
      filename = disposition.split("filename=")[1].replace(/['"]/g, "").trim();
    }

    link.download = filename;
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
    window.URL.revokeObjectURL(url);
  }
}
