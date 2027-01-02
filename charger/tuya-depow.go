package charger

// LICENSE

// Copyright (c) evcc.io (andig, naltatis, premultiply)

// This module is NOT covered by the MIT license. All rights reserved.

// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.

// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

// dé (depow) chargers via the local Tuya protocol, Tuya product ids gxrtu5vljdthtd3g and witok7vhhjohtr02.
// Tuya model ids differ per product, e.g. e1krltgk for witok7vhhjohtr02. Not all firmware versions report all data points.
//
// Sources: Tuya model definitions in make-all/tuya-local#3120, #3952 and Apollon77/ioBroker.tuya#747,
// tuya-local dewall_evcharger.yaml, vondraussen/de-wallbox-evcc-gateway.
//
//	DP   code                access  name (translated)           notes
//	101  x_work_state        rw      work state                  100 offline, 101 no vehicle, 200 vehicle connected, 201 charging complete (disconnect required),
//	                                                             202 waiting (schedule), 203 waiting (delay), 204 paused, 300 charging,
//	                                                             400 overcurrent, 401 overvoltage, 402 undervoltage, 403 overtemperature,
//	                                                             500 self test failed, 501 residual current, 502 relay welded,
//	                                                             503 residual current self test failed, 504 control pilot error,
//	                                                             505 other error, 506 diode failure, 507 earthing protection
//	102  x_metrics           ro      metrics                     {"L1":[V,A,P],"L2":[...],"L3":[...],"t":280,"p":39,"d":20110,"e":22}
//	                                                             about every 60 s without request, stale outside charging,
//	                                                             freezes until midnight when requested too often
//	                                                             V 0.1 V, A 0.1 A, P 0.1 kW, t 0.1 °C, p 0.1 kW, d session 0.1 s, e session 0.1 kWh, not reset on pause
//	103  x_selftest          ro      power-on self test result   unused according to vendor
//	104  x_alarm             ro      alarm                       {"t":"2025-10-23 21:30:00","v":<error code>}
//	105  x_charge_history    ro      charge history              last session {"t":"2026-09-05 13:15:20","s":"13:15","e":"10:50","d":77732,"c":62}, c 0.1 kWh
//	106  x_charger_info      rw      device info                 {"r":"Type B, AC 30mA + DC 6mA","fv":"2.9.3","cp":"11.5","t":"0","e":"0"}
//	                                                             r RCD type, fv firmware, cp control pilot voltage
//	107  x_adjust_current    ro      current presets (app)       "[6, 8, 10, 13, 16]", minimum used, maximum only without DP 152
//	108  x_downcounter       ro      countdown remaining         s
//	109  x_work_st_debug     ro      work state (debug)          SLEEP, IDLE, IDLEINS, WORKING, WAIT, ERRORPAUSE, PAUSE, STOP, EMPTY
//	110  x_single_fase_mode  rw      single/three phase mode     bool, not seen on firmware 2.9.3 and 9.2.9
//	111  x_debug             rw      spare                       string
//	140  x_do_charge         wr      enable/disable charging     write-only trigger, true start, false stop
//	141  x_do_reset          wr      factory reset               write-only trigger
//	142  x_do_reboot         wr      reboot                      write-only trigger
//	150  x_charge_current    rw      charging current            A, model range 6-32, 0 is not accepted by firmware 2.9.4
//	151  x_charge_mode       rw      charging mode               {"m":0,"dt":0,"ss":"00:00","se":"08:00"}, m 0 immediate, 2 schedule ss-se, user setting
//	152  x_max_current_cfg   rw      maximum charging current    A, installation limit, may exceed the presets (15 A AU model: presets up to 13)
//	153  x_lang_cfg          rw      language/debug config       string
//	154  x_socket_cfg        rw      earthing option             0 prompt, 1 charge directly, 2 cancel charging
//	155  x_nfc_cfg           rw      NFC                         bool
//	156  x_earch_free_cfg    rw      earth-free option           bool
//	157  x_product_variant   ro      product variant             0 default, 1 without NFC
//	188  x_heartbeat         rw      metrics request             true requests fast metrics updates, 1 s for ~10 s, then 3 s until ~30 s
//	189  dp_num              ro      counter                     reset at midnight, presumably daily report count
//	190  x_plug_charge       rw      plug and charge             bool, start charging when a vehicle is plugged in, user setting

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger/tuya"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/sponsor"
)

const (
	tuyaDepowDpWorkState = "101"
	tuyaDepowDpMetrics   = "102"
	tuyaDepowDpSteps     = "107"
	tuyaDepowDpCharge    = "140"
	tuyaDepowDpCurrent   = "150"
	tuyaDepowDpMaxConfig = "152"
	tuyaDepowDpNfc       = "155"
	tuyaDepowDpRefresh   = "188"

	tuyaDepowRefreshInterval = time.Minute
	tuyaDepowFrozenTimeout   = 5 * time.Minute
	tuyaDepowMaxCurrent      = 32 // model range of DP 150
)

// data point code names
var tuyaDepowDpNames = map[string]string{
	"101": "x_work_state",
	"102": "x_metrics",
	"103": "x_selftest",
	"104": "x_alarm",
	"105": "x_charge_history",
	"106": "x_charger_info",
	"107": "x_adjust_current",
	"108": "x_downcounter",
	"109": "x_work_st_debug",
	"110": "x_single_fase_mode",
	"111": "x_debug",
	"140": "x_do_charge",
	"141": "x_do_reset",
	"142": "x_do_reboot",
	"150": "x_charge_current",
	"151": "x_charge_mode",
	"152": "x_max_current_cfg",
	"153": "x_lang_cfg",
	"154": "x_socket_cfg",
	"155": "x_nfc_cfg",
	"156": "x_earch_free_cfg",
	"157": "x_product_variant",
	"188": "x_heartbeat",
	"189": "dp_num",
	"190": "x_plug_charge",
}

var tuyaDepowDefaultSteps = []int64{6, 8, 10, 13, 16}

type tuyaDepowMetrics struct {
	L1, L2, L3 [3]float64
	P          float64 `json:"p"`
	D          float64 `json:"d"`
	E          float64 `json:"e"`
}

// TuyaDepow charger implementation
type TuyaDepow struct {
	log  *util.Logger
	conn *tuya.Connection

	mu        sync.Mutex
	enabled   bool
	current   int64
	state     any
	refreshed time.Time

	duration float64
	updated  time.Time
	frozen   bool
}

func init() {
	registry.AddCtx("tuya-depow", NewTuyaDepowFromConfig)
}

// NewTuyaDepowFromConfig creates a dé charger from generic config
func NewTuyaDepowFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	var cc tuya.Config

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewTuyaDepow(ctx, cc)
}

// NewTuyaDepow creates a dé charger
func NewTuyaDepow(ctx context.Context, cc tuya.Config) (*TuyaDepow, error) {
	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.LoggerFromContext(ctx, "tuya-depow").Redact(cc.LocalKey)

	conn, dps, err := tuya.Dial(ctx, log, cc)
	if err != nil {
		return nil, err
	}

	wb := &TuyaDepow{
		log:     log,
		conn:    conn,
		enabled: tuyaDepowCharging(dps),
		current: tuyaDepowSteps(dps)[0],
	}

	if current := tuyaDepowInt(dps[tuyaDepowDpCurrent]); current > 0 {
		wb.current = current
	}

	return wb, nil
}

func tuyaDepowInt(v any) int64 {
	f, _ := v.(float64)
	return int64(f)
}

func tuyaDepowCharging(dps map[string]any) bool {
	return tuyaDepowInt(dps[tuyaDepowDpWorkState])/100 == 3
}

func tuyaDepowSteps(dps map[string]any) []int64 {
	if s, ok := dps[tuyaDepowDpSteps].(string); ok {
		var res []int64
		if err := json.Unmarshal([]byte(s), &res); err == nil && len(res) > 0 {
			return slices.Sorted(slices.Values(res))
		}
	}
	return tuyaDepowDefaultSteps
}

// Status implements the api.Charger interface
func (wb *TuyaDepow) Status() (api.ChargeStatus, error) {
	dps, err := wb.conn.Dps()
	if err != nil {
		return api.StatusNone, err
	}

	wb.refresh(dps[tuyaDepowDpWorkState])

	return tuyaDepowStatus(dps[tuyaDepowDpWorkState])
}

func tuyaDepowStatus(v any) (api.ChargeStatus, error) {
	code, ok := v.(float64)
	if !ok {
		return api.StatusNone, fmt.Errorf("invalid work state: %v", v)
	}

	switch state := int(code); state / 100 {
	case 1:
		return api.StatusA, nil
	case 2:
		return api.StatusB, nil
	case 3:
		return api.StatusC, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid work state: %d", state)
	}
}

var _ api.StatusReasoner = (*TuyaDepow)(nil)

// StatusReason implements the api.StatusReasoner interface
func (wb *TuyaDepow) StatusReason() (api.Reason, error) {
	dps, err := wb.conn.Dps()
	if err != nil {
		return api.ReasonUnknown, err
	}

	switch tuyaDepowInt(dps[tuyaDepowDpWorkState]) {
	case 200:
		if nfc, _ := dps[tuyaDepowDpNfc].(bool); nfc {
			return api.ReasonWaitingForAuthorization, nil
		}
	case 201:
		return api.ReasonDisconnectRequired, nil
	}

	return api.ReasonUnknown, nil
}

// Enabled implements the api.Charger interface
func (wb *TuyaDepow) Enabled() (bool, error) {
	wb.mu.Lock()
	defer wb.mu.Unlock()
	return wb.enabled, nil
}

// Enable implements the api.Charger interface
func (wb *TuyaDepow) Enable(enable bool) error {
	dps, err := wb.conn.Dps()
	if err != nil {
		return err
	}

	wb.mu.Lock()
	defer wb.mu.Unlock()

	// start/stop is write-only, the charging current must be re-sent
	set := map[string]any{tuyaDepowDpCharge: enable}
	if enable && tuyaDepowInt(dps[tuyaDepowDpCurrent]) != wb.current {
		set[tuyaDepowDpCurrent] = wb.current
	}

	if err := wb.conn.Set(set); err != nil {
		return err
	}

	wb.enabled = enable
	return nil
}

// MaxCurrent implements the api.Charger interface
func (wb *TuyaDepow) MaxCurrent(current int64) error {
	dps, err := wb.conn.Dps()
	if err != nil {
		return err
	}

	current = tuyaDepowCurrent(dps, current)

	wb.mu.Lock()
	wb.current = current
	wb.mu.Unlock()

	if tuyaDepowInt(dps[tuyaDepowDpCurrent]) == current {
		return nil
	}

	return wb.conn.Set(map[string]any{tuyaDepowDpCurrent: current})
}

// tuyaDepowLimits returns the lowest and highest supported current, the installation maximum takes precedence over the presets
func tuyaDepowLimits(dps map[string]any) (int64, int64) {
	steps := tuyaDepowSteps(dps)
	maxCurrent := steps[len(steps)-1]

	if limit := tuyaDepowInt(dps[tuyaDepowDpMaxConfig]); limit > 0 {
		maxCurrent = max(steps[0], min(limit, tuyaDepowMaxCurrent))
	}

	return steps[0], maxCurrent
}

// tuyaDepowCurrent clamps the requested current to the supported range
func tuyaDepowCurrent(dps map[string]any, current int64) int64 {
	minCurrent, maxCurrent := tuyaDepowLimits(dps)
	return min(max(current, minCurrent), maxCurrent)
}

var _ api.CurrentLimiter = (*TuyaDepow)(nil)

// GetMinMaxCurrent implements the api.CurrentLimiter interface
func (wb *TuyaDepow) GetMinMaxCurrent() (float64, float64, error) {
	dps, err := wb.conn.Dps()
	if err != nil {
		return 0, 0, err
	}

	minCurrent, maxCurrent := tuyaDepowLimits(dps)
	return float64(minCurrent), float64(maxCurrent), nil
}

// metrics returns the metrics data point and whether the charger is charging
func (wb *TuyaDepow) metrics() (tuyaDepowMetrics, bool, error) {
	var res tuyaDepowMetrics

	dps, err := wb.conn.Dps()
	if err != nil {
		return res, false, err
	}

	charging := tuyaDepowCharging(dps)
	if !charging {
		wb.resetFrozen()
	}

	s, ok := dps[tuyaDepowDpMetrics].(string)
	if !ok {
		return res, charging, api.ErrNotAvailable
	}

	if err := json.Unmarshal([]byte(s), &res); err != nil {
		return res, charging, err
	}

	if charging {
		wb.checkFrozen(res.D, time.Now())
	}

	return res, charging, nil
}

func (wb *TuyaDepow) resetFrozen() {
	wb.mu.Lock()
	defer wb.mu.Unlock()
	wb.updated, wb.frozen = time.Time{}, false
}

// the session duration advances with every metrics report, about once per minute even without request
func (wb *TuyaDepow) checkFrozen(duration float64, now time.Time) {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	if wb.updated.IsZero() || duration != wb.duration {
		if wb.frozen {
			wb.log.INFO.Println("metrics updating again")
		}

		wb.duration, wb.updated, wb.frozen = duration, now, false
		return
	}

	if !wb.frozen && now.Sub(wb.updated) > tuyaDepowFrozenTimeout {
		wb.frozen = true
		wb.log.WARN.Printf("metrics not updated for %v while charging, the charger may have used up its daily report limit until midnight", now.Sub(wb.updated).Round(time.Minute))
	}
}

// refresh requests fast metrics updates when the work state changes.
// Frequent requests use up a daily report budget, after which metrics freeze until midnight.
func (wb *TuyaDepow) refresh(state any) {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	if state == wb.state {
		return
	}

	if time.Since(wb.refreshed) > tuyaDepowRefreshInterval {
		if err := wb.conn.Set(map[string]any{tuyaDepowDpRefresh: true}); err != nil {
			return
		}
		wb.refreshed = time.Now()
	}

	wb.state = state
}

var _ api.Meter = (*TuyaDepow)(nil)

// CurrentPower implements the api.Meter interface
func (wb *TuyaDepow) CurrentPower() (float64, error) {
	res, charging, err := wb.metrics()
	if err != nil || !charging {
		return 0, err
	}
	return res.P * 100, nil
}

var _ api.ChargeRater = (*TuyaDepow)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (wb *TuyaDepow) ChargedEnergy() (float64, error) {
	res, _, err := wb.metrics()
	return res.E / 10, err
}

var _ api.PhaseCurrents = (*TuyaDepow)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *TuyaDepow) Currents() (float64, float64, float64, error) {
	res, charging, err := wb.metrics()
	if err != nil || !charging {
		return 0, 0, 0, err
	}
	return res.L1[1] / 10, res.L2[1] / 10, res.L3[1] / 10, nil
}

var _ api.PhaseVoltages = (*TuyaDepow)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *TuyaDepow) Voltages() (float64, float64, float64, error) {
	res, _, err := wb.metrics()
	return res.L1[0] / 10, res.L2[0] / 10, res.L3[0] / 10, err
}

var _ api.Diagnosis = (*TuyaDepow)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *TuyaDepow) Diagnose() {
	if dps, err := wb.conn.Dps(); err == nil {
		tuya.Diagnose(dps, tuyaDepowDpNames)
	}
}
