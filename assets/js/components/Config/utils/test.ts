import { isAxiosError, type AxiosResponse } from "axios";
import sleep from "@/utils/sleep";
import { ADMIN_PASSWORD_REQUIRED } from "../DeviceModal/index";
import { reportValidityInModal } from "./reportValidityInModal";

export type TestState = {
  isUnknown: boolean;
  isSuccess: boolean;
  isError: boolean;
  isRunning: boolean;
  result: Record<string, unknown> | null;
  error: string | null;
  errorLine: number | null;
};

export const initialTestState = (): TestState => ({
  isUnknown: true,
  isSuccess: false,
  isError: false,
  isRunning: false,
  result: null,
  error: null,
  errorLine: null,
});

const MIN_TEST_DURATION = 500;

export const performTest = async (
  state: TestState,
  api: () => Promise<Pick<AxiosResponse<Record<string, unknown>>, "status" | "data">>,
  form: HTMLElement | undefined
) => {
  if (form && !reportValidityInModal(form as HTMLFormElement)) return false;
  state.isUnknown = false;
  state.isSuccess = false;
  state.isRunning = true;
  const startTime = Date.now();
  try {
    const res = await api();
    if (res.status === ADMIN_PASSWORD_REQUIRED) {
      state.isUnknown = true; // not testable until the admin password is provided
      return false;
    }
    state.isError = false;
    state.error = null;
    state.errorLine = null;
    for (const [key, value] of Object.entries(res.data)) {
      if (value && typeof value === "object" && "error" in value && value.error) {
        state.isError = true;
        state.error = `${key}: ${value.error}`;
        return false;
      }
    }
    state.isSuccess = true;
    state.result = res.data;
    return true;
  } catch (e) {
    state.isError = true;
    const data = isAxiosError<{ error?: string; line?: number }>(e) ? e.response?.data : undefined;
    state.error = data?.error || (e instanceof Error ? e.message : String(e));
    state.errorLine = data?.line || null;
  } finally {
    const elapsed = Date.now() - startTime;
    const remainingTime = MIN_TEST_DURATION - elapsed;
    if (remainingTime > 0) {
      await sleep(remainingTime);
    }
    state.isRunning = false;
  }
  return false;
};
