import { reactive } from "vue";
import { isAxiosError } from "axios";
import api from "./api";

const restart = reactive({
  restartNeeded: false,
  restarting: false,
  navigateHomeAfterRestart: false,
});

export async function performRestart() {
  restart.restarting = true;
  restart.navigateHomeAfterRestart = false;
  try {
    await api.post("/system/shutdown");
  } catch (e) {
    // connection may drop before response
    if (isAxiosError(e) && e.response && e.response.status < 500) {
      restart.restarting = false;
      alert(`Unable to restart server. ${e}`);
    }
  }
}

export function restartComplete() {
  restart.restarting = false;
  restart.restartNeeded = false;
}

export function showRestarting() {
  restart.restarting = true;
}

export default restart;
