import fs from "fs";
import waitOn from "wait-on";
import axios from "axios";
import { spawn, execSync, ChildProcess } from "child_process";
import killPort from "kill-port";
import os from "os";
import path from "path";
import { Transform } from "stream";
import { test } from "@playwright/test";

const BINARY = "./evcc";
const IS_CI = !!process.env["GITHUB_ACTIONS"];
const LOG_ENABLED = !IS_CI;
// wait-on polls every 250ms by default, which adds up over hundreds of start/stop cycles
export const WAIT_OPTS = { interval: 50, window: 50, log: LOG_ENABLED };

// sometimes evcc startup fails due to infra issues in runner ususally fixed by retry. allowing some fails to avoid github annotations clutter
let allowedStartupFails = IS_CI ? 2 : 0;

// time zone the evcc instances run in, fixtures and expected times rely on it.
// The browser uses another one (playwright.config.ts)
// TEMPORARY: EVCC_TEST_TZ override for the time zone test matrix.
// Delete once the time zone work is merged, the fixed zone stays.
export const SERVER_TZ = process.env["EVCC_TEST_TZ"] || "Europe/Berlin";

function workerPort() {
  const index = Number(process.env["TEST_WORKER_INDEX"] ?? 0);
  return 11000 + index;
}

function ocppPort() {
  const index = Number(process.env["TEST_WORKER_INDEX"] ?? 0);
  return 12000 + index;
}

export function eebusPort() {
  const index = Number(process.env["TEST_WORKER_INDEX"] ?? 0);
  return 13000 + index;
}

function logPrefix() {
  return `[worker:${process.env["TEST_WORKER_INDEX"]}]`;
}

function createSteamLog() {
  return new Transform({
    transform(chunk: Buffer, _, callback) {
      const lines = chunk.toString().split("\n");
      lines.forEach((line: string) => {
        if (line.trim()) log(line);
      });
      callback();
    },
  });
}

function log(...args: any[]) {
  if (LOG_ENABLED) {
    console.log(logPrefix(), ...args);
  }
}

export function baseUrl() {
  return `http://localhost:${workerPort()}`;
}

function dbPath() {
  const file = `evcc-${workerPort()}.db`;
  return path.join(os.tmpdir(), file);
}

const DEFAULT_FLAGS = ["--disable-auth", "--disable-onboarding"];

export async function start(
  config?: string,
  sqlDump?: string | null,
  flags: string[] = DEFAULT_FLAGS
) {
  await _clean();
  if (sqlDump) {
    await _restoreDatabase(sqlDump);
  }
  return await _start(config, flags);
}

export async function stop(instance?: ChildProcess) {
  await _stop(instance);
  await _clean();
}

export async function restart(
  config?: string,
  flags: string[] = DEFAULT_FLAGS,
  alreadyStopped = false
) {
  if (!alreadyStopped) {
    await _stop();
  }
  await _start(config, flags);
}

async function _restoreDatabase(sqlDump: string) {
  log("loading database", dbPath(), sqlDump);
  execSync(`sqlite3 ${dbPath()} < tests/${sqlDump}`);
}

async function _start(config?: string, flags: string[] = []) {
  const configArgs = config ? ["--config", config.includes("/") ? config : `tests/${config}`] : [];
  const port = workerPort();
  const ocpp = ocppPort();
  const eebus = eebusPort();

  log(`wait until port ${port} is available`);
  // wait for port to be available
  await waitOn({ resources: [`tcp:${port}`], reverse: true, ...WAIT_OPTS });
  log(`starting evcc on ports ${port} (HTTP), ${ocpp} (OCPP) and ${eebus} (EEBus)`);
  const additionalFlags = [...flags, "--log", "debug,httpd:trace"];
  log("starting evcc", { config, port, ocpp, eebus, additionalFlags });
  const instance = spawn(BINARY, [...configArgs, ...additionalFlags], {
    env: {
      // no network scan
      EVCC_DISCOVERY_HOSTS: "[]",
      ...process.env,
      TZ: SERVER_TZ,
      EVCC_NETWORK_PORT: port.toString(),
      EVCC_OCPP_PORT: ocpp.toString(),
      EVCC_EEBUS_PORT: eebus.toString(),
      EVCC_DATABASE_DSN: dbPath(),
    },
    stdio: ["pipe", "pipe", "pipe"],
  });
  const steamLog = createSteamLog();
  instance.stdout.pipe(steamLog);
  instance.stderr.pipe(steamLog);
  instance.on("exit", (code) => {
    log("evcc terminated", { code, port, config });
    steamLog.end();
  });
  try {
    // wait for apiReady so tests don't race a half-started backend
    const jq = encodeURIComponent(".apiReady|select(.)");
    const ready = `${baseUrl().replace(/^http/, "http-get")}/api/state?jq=${jq}`;
    await waitOn({ resources: [ready], ...WAIT_OPTS, timeout: 90000 });
  } catch (error) {
    instance.kill("SIGKILL");
    console.error(logPrefix(), `evcc startup failed: ${error}`);

    if (allowedStartupFails > 0) {
      allowedStartupFails--;
      test.skip(true, `evcc startup timeout (${allowedStartupFails} skips remaining)`);
      return;
    }
    throw error;
  }
  return instance;
}

async function _stop(instance?: ChildProcess) {
  const port = workerPort();
  if (instance) {
    log("shutting down evcc hard", { port });
    instance.kill("SIGKILL");
    await waitOn({ resources: [`tcp:${port}`], reverse: true, ...WAIT_OPTS, timeout: 5000 });
    log("evcc is down", { port });
    return;
  }
  let cookie;
  try {
    // check if auth is required
    const res = await axios.get(`${baseUrl()}/api/auth/status`);
    log("auth status", res.status, res.statusText, res.data);
    // login required
    if (!res.data) {
      const res = await axios.post(`${baseUrl()}/api/auth/login`, { password: "secret" });
      log("login", res.status, res.statusText);
      cookie = res.headers["set-cookie"];
    }
    log("shutting down evcc", { port });
    await axios.post(`${baseUrl()}/api/system/shutdown`, {}, { headers: { cookie } });
  } catch (error) {
    const port = workerPort();
    log(`shutdown failed, last resort: kill by port`, port, error);
    try {
      await killPort(port);
      log(`killed process on port ${port}`);
    } catch (killError) {
      log(`no process found on port ${port} or kill failed:`, killError);
    }
  }
  log(`wait until port ${port} is closed`);
  await waitOn({ resources: [`tcp:${port}`], reverse: true, ...WAIT_OPTS, timeout: 5000 });
  log("evcc is down", { port });
}

async function _clean() {
  const db = dbPath();
  if (fs.existsSync(db)) {
    log("delete database", db);
    fs.unlinkSync(db);
  }
}
