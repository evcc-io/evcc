/* eslint-disable no-unused-vars */
// live state of the demo, the devices in demo.sql call these functions
var state = {
  batterypower: 0,
  batterySoc: 55,
  batteryMode: 1,
  ts: {},
  loadpoints: [
    { enabled: true, vehicleSoc: 62, capacity: 44, maxcurrent: 6, phases: 3, chargepower: 0 },
    { enabled: false, vehicleSoc: 22, capacity: 80, maxcurrent: 0, phases: 3, chargepower: 0 },
  ],
  heatpump: { mode: 2, power: 0, temp: 48 },
};

// hours since the previous call for key
function elapsed(key) {
  var now = Date.now();
  var res = (now - (state.ts[key] || now)) / 3.6e6;
  state.ts[key] = now;
  return res;
}

// charge power follows current and phases, the vehicle fills up with it and starts over at 90 %
function chargePower(i) {
  var lp = state.loadpoints[i];
  lp.vehicleSoc += (lp.chargepower * elapsed("loadpoint" + i)) / (10 * lp.capacity);
  if (lp.vehicleSoc >= 90) lp.vehicleSoc = 20;
  lp.chargepower = lp.enabled ? lp.maxcurrent * 230 * lp.phases : 0;
  return lp.chargepower;
}

function chargerStatus(i) {
  return state.loadpoints[i].enabled ? "C" : "B";
}

// the battery covers the house. Mode 2 holds, mode 3 charges from the grid
function gridPower() {
  var load =
    state.loadpoints[0].chargepower +
    state.loadpoints[1].chargepower +
    state.heatpump.power +
    demo.home();
  var surplus = demo.pv(0) + demo.pv(1) + demo.pv(2) - load;
  var soc = state.batterySoc;
  var max = demo.battery.power;
  var mode = state.batteryMode;
  var power =
    mode === 3
      ? -max
      : surplus > 0
        ? -Math.min(surplus, max)
        : mode === 2
          ? 0
          : Math.min(-surplus, max);
  state.batterypower = (power < 0 ? soc < 100 : soc > 5) ? power : 0;
  state.batterySoc = Math.max(
    0,
    Math.min(100, soc - (state.batterypower * elapsed("battery")) / (10 * demo.battery.capacity))
  );
  return -surplus - state.batterypower;
}

// mode 3 boosts
function heatPower() {
  var hp = state.heatpump;
  hp.power = hp.mode === 3 ? 3600 + 150 * Math.random() : demo.heat();
  return hp.power;
}

// K per hour, the tank starts over once it is hot
function heatTemp() {
  var hp = state.heatpump;
  hp.temp += (hp.mode === 3 ? 1.6 : -0.0004 * demo.heat()) * elapsed("heatpump");
  if (hp.temp >= 65 || hp.temp < 45) hp.temp = 45;
  return hp.temp;
}
