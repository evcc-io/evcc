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

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
)

// SmaModbus charger implementation for the SMA eCharger (Modbus profile SW 2.7)
type SmaModbus struct {
	implement.Caps
	log        *util.Logger
	conn       *modbus.Connection
	mu         sync.Mutex
	setpoint   *uint32   // last written WSptMin and WSptMax
	renew      time.Time // next setpoint renewal
	refresh    time.Duration
	enabled    bool
	power      float64
	phases     int
	switchable bool // charger selects 1p or 3p by setpoint power
	current    float64
	minCurrent float64
	maxCurrent float64
	minPower   float64
	maxPower   float64
	voltage    float64
}

const (
	// input registers
	smaModbusRegMainModel   = 30051 // UINT32
	smaModbusRegModel       = 30053 // UINT32
	smaModbusRegVendor      = 30055 // UINT32
	smaModbusRegPkgRev      = 30059 // UINT32
	smaModbusRegSerial      = 35549 // STRING
	smaModbusRegSwRev       = 35565 // STRING
	smaModbusRegHealth      = 35465 // ENUM32
	smaModbusRegEvent       = 30213 // UINT32
	smaModbusRegLimitSrc    = 35547 // UINT32
	smaModbusRegMaxPowerRtg = 33019 // INT32 W
	smaModbusRegPowers      = 30777 // INT32 W L1-L3
	smaModbusRegVoltages    = 30783 // UINT32 0.01 V L1-L3
	smaModbusRegCurrents    = 30977 // INT32 0.001 A L1-L3
	smaModbusRegSession     = 35453 // UINT64 Wh
	smaModbusRegPower       = 35457 // INT32 W
	smaModbusRegEnergy      = 35459 // UINT64 Wh
	smaModbusRegStatus      = 35463 // ENUM32

	// holding registers
	smaModbusRegOutPhs     = 40183 // UINT32, phase assignment
	smaModbusRegVRef       = 40472 // UINT32 V, nominal grid voltage
	smaModbusRegMaxCurrent = 40480 // UINT32 0.001 A
	smaModbusRegCtlComMss  = 41193 // UINT32, behaviour after the control timeout, 2507 fallback values, 2506 stop
	smaModbusRegMinCurrent = 41473 // UINT32 0.1 A
	smaModbusRegMode       = 41471 // ENUM32
	smaModbusRegRelease    = 41475 // ENUM32
	smaModbusRegChargeLock = 41477 // ENUM32, access management: free charging mode or app/RFID release
	smaModbusRegStpWhenFl  = 41485 // UINT32, disconnect after full charge
	smaModbusRegUseMeter   = 41489 // UINT32, operation with grid connection point meter
	smaModbusRegWSptMax    = 41431 // INT32 W, active power setpoint upper bound
	smaModbusRegWSptMin    = 41433 // INT32 W, active power setpoint lower bound
	smaModbusRegTmsOutPrc  = 41525 // UINT32 0.01 s, active power control timeout
	smaModbusRegMaxPower   = 44383 // INT32 W, configured maximum power WMaxIn, must not be used for control
	smaModbusRegMinPower   = 44387 // INT32 W

	smaModbusYes          = 1129
	smaModbusFallback     = 2507 // CtlComMssMod: apply fallback values
	smaModbusChargeLockOn = smaModbusYes
	smaModbusReleased     = 5172

	smaModbusNaN32 = 0x80000000

	// setpoint refresh if the control timeout is unknown
	smaModbusRefresh = 30 * time.Second

	// setpoint renewal retry after a failed write
	smaModbusRetry = 5 * time.Second

	// the charger rounds the phase current derived from the setpoint to this resolution
	smaModbusCurrentStep = 0.1
)

func init() {
	registry.AddCtx("sma-modbus", NewSmaModbusFromConfig)
}

// NewSmaModbusFromConfig creates a SMA eCharger from generic config
func NewSmaModbusFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := modbus.Settings{
		ID: 3,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewSmaModbus(ctx, cc)
}

// NewSmaModbus creates SMA eCharger charger
func NewSmaModbus(ctx context.Context, settings modbus.Settings) (api.Charger, error) {
	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.NewLogger("sma-modbus")
	conn.Logger(log.TRACE)

	wb := &SmaModbus{
		Caps:       implement.New(),
		log:        log,
		conn:       conn,
		phases:     3,
		minCurrent: 6,
		voltage:    grid.Voltage,
		refresh:    smaModbusRefresh,
	}

	if enabled, err := wb.Enabled(); err == nil {
		wb.enabled = enabled
	}

	// setpoints are limited to the configured power range
	if v, err := wb.readHolding32(smaModbusRegMinCurrent); err == nil {
		if c := smaModbusUint32(v) / 10; c > 0 {
			wb.minCurrent = c
		}
	}
	if v, err := wb.readHolding32(smaModbusRegMaxCurrent); err == nil {
		wb.maxCurrent = smaModbusUint32(v) / 1e3
	}
	// power limits are reported as negative consumption values
	if v, err := wb.readHolding32(smaModbusRegMinPower); err == nil {
		wb.minPower = math.Abs(smaModbusInt32(v))
	}
	if v, err := wb.readHolding32(smaModbusRegMaxPower); err == nil {
		wb.maxPower = math.Abs(smaModbusInt32(v))
	}
	// phase voltage expected, a line voltage reference is not supported
	if v, err := wb.readHolding32(smaModbusRegVRef); err == nil {
		if u := smaModbusUint32(v); u > 0 && u < 300 {
			wb.voltage = u
		}
	}

	wb.switchable = wb.phaseSwitching()
	if wb.switchable {
		implement.Has(wb, implement.PhaseSwitcher(wb.phases1p3p))
		implement.Has(wb, implement.PhaseGetter(wb.getPhases))

		// the charger may already run a 1p setpoint after a restart
		if v, err := wb.readHolding32(smaModbusRegWSptMin); err == nil && v != 0 && v != smaModbusNaN32 {
			wb.power = math.Abs(smaModbusInt32(v))
			wb.phases = wb.phasesFor(wb.power)
			// phase switching reapplies the current before the loadpoint sets one
			wb.current = wb.power / grid.Factor(wb.phases) / wb.voltage
		}
	} else {
		wb.phases = 1
	}

	// disconnecting after full charge ends the session on the charger side
	if v, err := wb.readHolding32(smaModbusRegStpWhenFl); err == nil && v == smaModbusYes {
		log.WARN.Println(`"Disconnect after full charge" must be set to "No"`)
	}

	// the charger's own surplus control must not compete with evcc
	if v, err := wb.readHolding32(smaModbusRegUseMeter); err == nil && v == smaModbusYes {
		log.WARN.Println(`"Operation with grid connection point meter" should be set to "No"`)
	}

	// with fallback values the charger resumes full power once evcc stops rewriting the setpoint
	if v, err := wb.readHolding32(smaModbusRegCtlComMss); err == nil && v == smaModbusFallback {
		log.WARN.Println(`"External active power setpoint, fallback behavior" applies fallback values, the charger charges at full power if evcc stops. Consider setting it to stop`)
	}

	// setpoints fall back after the control timeout
	if v, err := wb.readHolding32(smaModbusRegTmsOutPrc); err == nil {
		if timeout := time.Duration(smaModbusUint32(v)*10) * time.Millisecond; timeout > 0 {
			wb.refresh = max(timeout/2, time.Second)
		}
	}

	// renew an existing setpoint right away, the charger may already run on fallback values and the loadpoint does not rewrite an unchanged state
	if v, err := wb.readHolding32(smaModbusRegWSptMin); err == nil && v != smaModbusNaN32 {
		wb.setpoint = &v
		wb.renew = time.Now()
	}

	go wb.watchdog(ctx)

	return wb, nil
}

// watchdog rewrites the setpoint before the charger falls back after the control timeout
func (wb *SmaModbus) watchdog(ctx context.Context) {
	for {
		wb.mu.Lock()
		wait := wb.refresh
		if wb.setpoint != nil {
			wait = time.Until(wb.renew)
		}
		wb.mu.Unlock()

		// a failed write moves the deadline forward, check at least at the retry interval
		wait = min(wait, smaModbusRetry)

		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}

		wb.mu.Lock()
		if wb.setpoint != nil && !time.Now().Before(wb.renew) {
			next := wb.refresh
			if err := wb.writeSetpoint(*wb.setpoint); err != nil {
				wb.log.ERROR.Println("watchdog:", err)
				next = min(next, smaModbusRetry)
			}
			wb.renew = time.Now().Add(next)
		}
		wb.mu.Unlock()
	}
}

// writeSetpoint writes WSptMax and WSptMin to the same value, making the setpoint exact in all charging modes
func (wb *SmaModbus) writeSetpoint(val uint32) error {
	b := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, val), val)
	_, err := wb.conn.WriteMultipleRegisters(smaModbusRegWSptMax, 4, b)
	return err
}

// applySetpoint writes the setpoint, zero while disabled
func (wb *SmaModbus) applySetpoint() error {
	var val uint32
	if wb.enabled {
		// consumption is negative
		val = uint32(int32(-math.Ceil(wb.power)))
	}

	if err := wb.writeSetpoint(val); err != nil {
		// the write may have reached the charger, the watchdog retries the lower of both values
		if wb.setpoint == nil || math.Abs(smaModbusInt32(*wb.setpoint)) > math.Abs(smaModbusInt32(val)) {
			wb.setpoint = &val
		}
		wb.renew = time.Now().Add(smaModbusRetry)
		return err
	}

	wb.setpoint = &val

	wb.renew = time.Now().Add(wb.refresh)

	return nil
}

// read32 reads count consecutive 32 bit input registers
func (wb *SmaModbus) read32(reg uint16, count int) ([]uint32, error) {
	b, err := wb.conn.ReadInputRegisters(reg, uint16(2*count))
	if err != nil {
		return nil, err
	}

	res := make([]uint32, count)
	for i := range res {
		res[i] = binary.BigEndian.Uint32(b[4*i:])
	}

	return res, nil
}

// smaModbusInt32 converts a signed 32 bit value, treating NaN as zero
func smaModbusInt32(u uint32) float64 {
	if u == smaModbusNaN32 {
		return 0
	}
	return float64(int32(u))
}

// Status implements the api.Charger interface
func (wb *SmaModbus) Status() (api.ChargeStatus, error) {
	v, err := wb.read32(smaModbusRegStatus, 1)
	if err != nil {
		return api.StatusNone, err
	}

	switch s := v[0]; s {
	case 200111: // not connected
		return api.StatusA, nil
	case 200112, 200114, 5169: // sleeping, charge target reached, locked
		return api.StatusB, nil
	case 200113: // charging
		return api.StatusC, nil
	default: // 200106 warning, 200115 error
		return api.StatusNone, fmt.Errorf("invalid status: %d", s)
	}
}

var _ api.StatusReasoner = (*SmaModbus)(nil)

// StatusReason implements the api.StatusReasoner interface
func (wb *SmaModbus) StatusReason() (api.Reason, error) {
	lock, err := wb.readHolding32(smaModbusRegChargeLock)
	if err != nil || lock != smaModbusChargeLockOn {
		return api.ReasonUnknown, err
	}

	release, err := wb.readHolding32(smaModbusRegRelease)
	if err != nil || release == smaModbusReleased {
		return api.ReasonUnknown, err
	}

	return api.ReasonWaitingForAuthorization, nil
}

// Enabled implements the api.Charger interface
func (wb *SmaModbus) Enabled() (bool, error) {
	v, err := wb.readHolding32(smaModbusRegWSptMin)
	if err != nil {
		return false, err
	}

	// NaN means no setpoint, the charger is not limited
	enabled := v != 0

	// keep the cached state in sync, current changes are only written while enabled
	wb.mu.Lock()
	wb.enabled = enabled
	wb.mu.Unlock()

	return enabled, nil
}

// Enable implements the api.Charger interface
func (wb *SmaModbus) Enable(enable bool) error {
	power := wb.power
	if enable && power == 0 {
		power = wb.calcPower(wb.minCurrent, wb.phases)
	}

	wb.mu.Lock()
	defer wb.mu.Unlock()

	enabled := wb.enabled
	wb.enabled = enable
	wb.power = power

	if err := wb.applySetpoint(); err != nil {
		wb.enabled = enabled
		return err
	}

	return nil
}

// MaxCurrent implements the api.Charger interface
func (wb *SmaModbus) MaxCurrent(current int64) error {
	return wb.MaxCurrentMillis(float64(current))
}

var _ api.ChargerEx = (*SmaModbus)(nil)

// MaxCurrentMillis implements the api.ChargerEx interface
func (wb *SmaModbus) MaxCurrentMillis(current float64) error {
	// lower currents are raised to the minimum current, a rejected value would keep the last setpoint active
	if current <= 0 {
		return fmt.Errorf("invalid current %.1f", current)
	}

	if err := wb.setPower(current, wb.phases); err != nil {
		return err
	}

	wb.current = current

	return nil
}

// setPower stores the power limit and writes it while enabled, the charger selects 1p or 3p internally based on it
func (wb *SmaModbus) setPower(current float64, phases int) error {
	power := wb.calcPower(current, phases)

	wb.mu.Lock()
	defer wb.mu.Unlock()

	prev := wb.power
	wb.power = power

	if !wb.enabled {
		return nil
	}

	if err := wb.applySetpoint(); err != nil {
		wb.power = prev
		return err
	}

	return nil
}

// calcPower converts current and phases to the charging power within the charger limits
func (wb *SmaModbus) calcPower(current float64, phases int) float64 {
	// the charger derives the phase current from the setpoint and pauses below its minimum current
	current = max(current, wb.minCurrent)

	power := wb.currentToPower(current, phases)

	// keep the setpoint on the side of the threshold that selects the requested phases
	if wb.switchable {
		if phases == 1 {
			power = min(power, math.Floor(wb.phasePower(wb.phaseCurrent()-smaModbusCurrentStep)))
		} else {
			power = max(power, math.Ceil(wb.phasePower(wb.phaseCurrent())))
		}
	}

	if wb.minPower > 0 {
		power = max(power, wb.minPower)
	}
	if wb.maxPower > 0 {
		power = min(power, wb.maxPower)
	}

	return power
}

// phaseSwitching reports whether the charger is able to charge 1p and 3p
func (wb *SmaModbus) phaseSwitching() bool {
	if wb.maxPower > 0 && wb.maxPower < wb.phasePower(wb.phaseCurrent()) {
		wb.log.DEBUG.Printf("max power %.0fW below 3p threshold, charging 1p only", wb.maxPower)
		return false
	}

	// a three phase charger may be installed on a single phase: 325 L1, 327 L2, 329 L3
	if v, err := wb.readHolding32(smaModbusRegOutPhs); err == nil && (v == 325 || v == 327 || v == 329) {
		wb.log.DEBUG.Println("single phase installation")
		return false
	}

	// single phase devices are rated for the max current on one phase
	if v, err := wb.read32(smaModbusRegMaxPowerRtg, 1); err == nil && wb.maxCurrent > 0 {
		if rated := math.Abs(smaModbusInt32(v[0])); rated > 0 && math.Round(rated/wb.currentToPower(wb.maxCurrent, 1)) == 1 {
			wb.log.DEBUG.Println("single phase device")
			return false
		}
	}

	return true
}

// phases1p3p implements the api.PhaseSwitcher interface
func (wb *SmaModbus) phases1p3p(phases int) error {
	// loadpoint may not rewrite an unchanged current, hence apply the new phases immediately
	if wb.current > 0 {
		if err := wb.setPower(wb.current, phases); err != nil {
			return err
		}
	}

	wb.phases = phases

	return nil
}

// getPhases implements the api.PhaseGetter interface
func (wb *SmaModbus) getPhases() (int, error) {
	v, err := wb.readHolding32(smaModbusRegWSptMin)
	if err != nil {
		return 0, err
	}

	var power float64
	switch v {
	case smaModbusNaN32: // not limited, the charger uses its configured maximum
		power = wb.maxPower
	case 0: // disabled, phases follow the stored setpoint on enable
		wb.mu.Lock()
		power = wb.power
		wb.mu.Unlock()
	default:
		power = smaModbusInt32(v)
	}

	if power == 0 {
		return 0, nil
	}

	return wb.phasesFor(math.Abs(power)), nil
}

// phasesFor returns the phases the charger selects for the setpoint power, the current phases within its hysteresis
func (wb *SmaModbus) phasesFor(power float64) int {
	switch {
	case power < wb.phasePower(wb.phaseCurrent()-smaModbusCurrentStep/2):
		return 1
	case power >= wb.phasePower(wb.phaseCurrent()):
		return 3
	default:
		return wb.phases
	}
}

// phaseCurrent returns the phase current from which the charger selects 3p, as specified by SMA
func (wb *SmaModbus) phaseCurrent() float64 {
	return math.Round(wb.minCurrent*105) / 100
}

// phasePower returns the 3p setpoint power for the phase current as the charger calculates it
func (wb *SmaModbus) phasePower(current float64) float64 {
	return current * 3 * wb.voltage
}

// currentToPower converts per-phase current to total power at the charger's nominal voltage
func (wb *SmaModbus) currentToPower(current float64, phases int) float64 {
	return current * grid.Factor(phases) * wb.voltage
}

var _ api.Meter = (*SmaModbus)(nil)

// CurrentPower implements the api.Meter interface
func (wb *SmaModbus) CurrentPower() (float64, error) {
	v, err := wb.read32(smaModbusRegPower, 1)
	if err != nil {
		return 0, err
	}

	return smaModbusInt32(v[0]), nil
}

// energy reads a 64 bit Wh counter in kWh, treating NaN as zero
func (wb *SmaModbus) energy(reg uint16) (float64, error) {
	b, err := wb.conn.ReadInputRegisters(reg, 4)
	if err != nil {
		return 0, err
	}

	u := binary.BigEndian.Uint64(b)
	if u == math.MaxUint64 {
		return 0, nil
	}

	return float64(u) / 1e3, nil
}

var _ api.MeterEnergy = (*SmaModbus)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (wb *SmaModbus) TotalEnergy() (float64, error) {
	return wb.energy(smaModbusRegEnergy)
}

var _ api.ChargeRater = (*SmaModbus)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (wb *SmaModbus) ChargedEnergy() (float64, error) {
	return wb.energy(smaModbusRegSession)
}

// phaseValues reads three 32 bit phase values; abs since grid measurements may be signed from the grid perspective
func (wb *SmaModbus) phaseValues(reg uint16, scale float64, signed bool) (float64, float64, float64, error) {
	v, err := wb.read32(reg, 3)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i, u := range v {
		if signed {
			res[i] = math.Abs(smaModbusInt32(u)) * scale
		} else if u != math.MaxUint32 {
			res[i] = float64(u) * scale
		}
	}

	return res[0], res[1], res[2], nil
}

var _ api.PhasePowers = (*SmaModbus)(nil)

// Powers implements the api.PhasePowers interface
func (wb *SmaModbus) Powers() (float64, float64, float64, error) {
	return wb.phaseValues(smaModbusRegPowers, 1, true)
}

var _ api.PhaseCurrents = (*SmaModbus)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *SmaModbus) Currents() (float64, float64, float64, error) {
	return wb.phaseValues(smaModbusRegCurrents, 0.001, true)
}

var _ api.PhaseVoltages = (*SmaModbus)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *SmaModbus) Voltages() (float64, float64, float64, error) {
	return wb.phaseValues(smaModbusRegVoltages, 0.01, false)
}

// readString reads a UTF-8 string input register of count 16 bit words
func (wb *SmaModbus) readString(reg uint16, count uint16) (string, error) {
	b, err := wb.conn.ReadInputRegisters(reg, count)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(strings.TrimRight(string(b), "\x00")), nil
}

// readHolding32 reads a 32 bit holding register
func (wb *SmaModbus) readHolding32(reg uint16) (uint32, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 2)
	if err != nil {
		return 0, err
	}

	return binary.BigEndian.Uint32(b), nil
}

// smaModbusUint32 converts an unsigned 32 bit value, treating NaN as zero
func smaModbusUint32(u uint32) float64 {
	if u == math.MaxUint32 {
		return 0
	}
	return float64(u)
}

var _ api.CurrentLimiter = (*SmaModbus)(nil)

// GetMinMaxCurrent implements the api.CurrentLimiter interface
func (wb *SmaModbus) GetMinMaxCurrent() (float64, float64, error) {
	if wb.minCurrent == 0 || wb.maxCurrent == 0 {
		return 0, 0, api.ErrNotAvailable
	}

	return wb.minCurrent, wb.maxCurrent, nil
}

var _ api.Diagnosis = (*SmaModbus)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *SmaModbus) Diagnose() {
	for _, r := range []struct {
		name string
		reg  uint16
	}{
		{"Parameter.Nameplate.MainModel", smaModbusRegMainModel},
		{"Parameter.Nameplate.Model", smaModbusRegModel},
		{"Parameter.Nameplate.Vendor", smaModbusRegVendor},
		{"Parameter.Nameplate.PkgRev", smaModbusRegPkgRev},
		{"Measurement.Operation.EVeh.ChaStt", smaModbusRegStatus},
		{"Measurement.Operation.EVeh.Health", smaModbusRegHealth},
		{"Measurement.Operation.Evt.Msg", smaModbusRegEvent},
		{"Measurement.Operation.WMaxLimSrc", smaModbusRegLimitSrc},
	} {
		if v, err := wb.read32(r.reg, 1); err == nil {
			fmt.Printf("\t%s:\t%d\n", r.name, v[0])
		}
	}

	if v, err := wb.read32(smaModbusRegMaxPowerRtg, 1); err == nil {
		fmt.Printf("\t%s:\t%d\n", "Parameter.Inverter.WMaxInRtg", int32(v[0]))
	}

	for _, r := range []struct {
		name string
		reg  uint16
	}{
		{"Parameter.Nameplate.ChrgCtrl.SerNumTxt", smaModbusRegSerial},
		{"Parameter.Nameplate.ChrgCtrl.SwRevTxt", smaModbusRegSwRev},
	} {
		if s, err := wb.readString(r.reg, 16); err == nil {
			fmt.Printf("\t%s:\t%s\n", r.name, s)
		}
	}

	for _, r := range []struct {
		name string
		reg  uint16
	}{
		{"Parameter.Chrg.ActChaMod", smaModbusRegMode},
		{"Parameter.Chrg.ChrgApv", smaModbusRegRelease},
		{"Parameter.Chrg.ChrgLok", smaModbusRegChargeLock},
		{"Parameter.Chrg.StpWhenFl", smaModbusRegStpWhenFl},
		{"Parameter.Chrg.UseEnergyMeter", smaModbusRegUseMeter},
		{"Setpoint.PlantControl.Inverter.WModCfg.WCtlComCfg.WSptMax", smaModbusRegWSptMax},
		{"Setpoint.PlantControl.Inverter.WModCfg.WCtlComCfg.WSptMin", smaModbusRegWSptMin},
		{"Parameter.Inverter.CtlComCfg.WCtlCom.TmsOutPrc", smaModbusRegTmsOutPrc},
		{"Parameter.Inverter.CtlComCfg.WCtlCom.CtlComMssMod", smaModbusRegCtlComMss},
		{"Parameter.Inverter.OutPhs", smaModbusRegOutPhs},
		{"Parameter.Inverter.WMaxIn", smaModbusRegMaxPower},
		{"Parameter.Inverter.WMinIn", smaModbusRegMinPower},
		{"Parameter.Inverter.PlntCtl.VRef", smaModbusRegVRef},
		{"Parameter.Nameplate.ARtg", smaModbusRegMaxCurrent},
		{"Parameter.Chrg.AMinCha", smaModbusRegMinCurrent},
	} {
		if b, err := wb.conn.ReadHoldingRegisters(r.reg, 2); err == nil {
			fmt.Printf("\t%s:\t%d\n", r.name, int32(binary.BigEndian.Uint32(b)))
		}
	}
}
