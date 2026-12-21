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
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
	gridx "github.com/grid-x/modbus"
	"github.com/volkszaehler/mbmd/encoding"
)

// PCElectricModbus is an api.Charger implementation for PC Electric wallboxes
// with LCWB 2.0 controller, e.g. EV11.3
type PCElectricModbus struct {
	implement.Caps
	log     *util.Logger
	conn    *modbus.Connection
	mu      sync.Mutex
	current uint16 // mA
	phases  int    // 0 without phase switching, the setpoint then never selects phases
}

// register addresses are the documented 4xxxx numbers minus 40001
const (
	// read
	pceRegStatus          = 100 // uint16
	pceRegPhaseAutoswitch = 103 // uint16
	pceRegSessionEnergy   = 106 // uint16, kWh/100
	pceRegError           = 110 // uint16
	pceRegFirmware        = 135 // 4 byte ascii
	pceRegHardware        = 137 // uint16
	pceRegPower           = 144 // uint16, W
	pceRegVoltages        = 150 // 3x uint16, V/10
	pceRegCurrents        = 153 // 3x uint16, mA
	pceRegEnergy          = 159 // uint32, kWh/10

	// write
	pceRegChargingCurrent = 200 // uint16, mA, bit 15 selects three phases
	pceRegHeartbeat       = 203 // uint16

	pcePhases3p = 1 << 15

	pceMinCurrent = 6
	pceMaxCurrent = 16

	// the heartbeat value must change at least every 60s
	pceHeartbeatInterval = 20 * time.Second
)

func init() {
	registry.AddCtx("pcelectric-modbus", NewPCElectricModbusFromConfig)
}

// NewPCElectricModbusFromConfig creates a PC Electric charger from generic config
func NewPCElectricModbusFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := modbus.TcpSettings{
		ID: 1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewPCElectricModbus(ctx, cc)
}

// NewPCElectricModbus creates PC Electric charger
func NewPCElectricModbus(ctx context.Context, settings modbus.TcpSettings) (api.Charger, error) {
	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.NewLogger("pcelectric")
	conn.Logger(log.TRACE)

	wb := &PCElectricModbus{
		Caps:    implement.New(),
		log:     log,
		conn:    conn,
		current: pceMinCurrent * 1e3,
	}

	b, err := wb.conn.ReadHoldingRegisters(pceRegPhaseAutoswitch, 1)
	if err != nil && !pceUnsupported(err) {
		return nil, fmt.Errorf("phase autoswitch: %w", err)
	}
	if err == nil && encoding.Uint16(b) == 1 {
		wb.phases = 3
		implement.Has(wb, implement.PhaseSwitcher(wb.phases1p3p))
		implement.Has(wb, implement.PhaseGetter(wb.getPhases))
	}

	// adopt the active setpoint
	b, err = wb.conn.ReadHoldingRegisters(pceRegChargingCurrent, 1)
	if err != nil {
		return nil, fmt.Errorf("charging current: %w", err)
	}
	if u := encoding.Uint16(b); u != 0 {
		current, phases := pceDecode(u)
		wb.current = current
		if wb.phases != 0 {
			wb.phases = phases
		}
	}

	hasMeter, err := wb.hasMeter()
	if err != nil {
		return nil, fmt.Errorf("meter: %w", err)
	}
	if hasMeter {
		implement.Has(wb, implement.Meter(wb.currentPower))
		implement.Has(wb, implement.MeterEnergy(wb.totalEnergy))
		implement.Has(wb, implement.PhaseCurrents(wb.currents))
		implement.Has(wb, implement.PhaseVoltages(wb.voltages))
		implement.Has(wb, implement.ChargeRater(wb.chargedEnergy))
	}

	go wb.heartbeat(ctx)

	return wb, nil
}

// hasMeter detects a meter by its energy reading
func (wb *PCElectricModbus) hasMeter() (bool, error) {
	energy, err := wb.totalEnergy()
	if pceUnsupported(err) {
		// firmware before 0.25 lacks the meter registers
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return energy > 0, nil
}

// pceUnsupported reports whether the device rejected a register as not available
func pceUnsupported(err error) bool {
	var me *gridx.Error
	return errors.As(err, &me) && (me.ExceptionCode == gridx.ExceptionCodeIllegalFunction || me.ExceptionCode == gridx.ExceptionCodeIllegalDataAddress)
}

// pceEncode combines current and phases into the charging current setpoint
func pceEncode(current uint16, phases int) uint16 {
	if phases == 3 {
		return current | pcePhases3p
	}
	return current
}

// pceDecode splits the charging current setpoint into current and phases
func pceDecode(u uint16) (uint16, int) {
	if u&pcePhases3p != 0 {
		return u &^ pcePhases3p, 3
	}
	return u, 1
}

func (wb *PCElectricModbus) heartbeat(ctx context.Context) {
	var u uint16

	for tick := time.Tick(pceHeartbeatInterval); ; {
		select {
		case <-tick:
		case <-ctx.Done():
			return
		}

		u++
		if _, err := wb.conn.WriteSingleRegister(pceRegHeartbeat, u); err != nil {
			wb.log.ERROR.Println("heartbeat:", err)
		}
	}
}

// Status implements the api.Charger interface
func (wb *PCElectricModbus) Status() (api.ChargeStatus, error) {
	b, err := wb.conn.ReadHoldingRegisters(pceRegStatus, 1)
	if err != nil {
		return api.StatusNone, err
	}

	switch status := encoding.Uint16(b); status {
	case 1, 2: // A1, A2
		return api.StatusA, nil
	case 3, 4, 5: // B1, B2, C1
		return api.StatusB, nil
	case 6: // C2
		return api.StatusC, nil
	case 7: // F
		b, err := wb.conn.ReadHoldingRegisters(pceRegError, 1)
		if err != nil {
			return api.StatusNone, err
		}
		return api.StatusNone, fmt.Errorf("error: %d", encoding.Uint16(b)&0x0F)
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", status)
	}
}

// Enabled implements the api.Charger interface
func (wb *PCElectricModbus) Enabled() (bool, error) {
	b, err := wb.conn.ReadHoldingRegisters(pceRegChargingCurrent, 1)
	if err != nil {
		return false, err
	}

	return encoding.Uint16(b) != 0, nil
}

// Enable implements the api.Charger interface
func (wb *PCElectricModbus) Enable(enable bool) error {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	var u uint16
	if enable {
		u = pceEncode(wb.current, wb.phases)
	}

	_, err := wb.conn.WriteSingleRegister(pceRegChargingCurrent, u)
	return err
}

// update writes the setpoint if the charger is enabled, zero would pause it. Callers must hold mu.
func (wb *PCElectricModbus) update(current uint16, phases int) error {
	// cache first so a later enable applies the request even if this write fails
	wb.current, wb.phases = current, phases

	enabled, err := wb.Enabled()
	if err != nil || !enabled {
		return err
	}

	_, err = wb.conn.WriteSingleRegister(pceRegChargingCurrent, pceEncode(current, phases))
	return err
}

// MaxCurrent implements the api.Charger interface
func (wb *PCElectricModbus) MaxCurrent(current int64) error {
	return wb.MaxCurrentMillis(float64(current))
}

var _ api.ChargerEx = (*PCElectricModbus)(nil)

// MaxCurrentMillis implements the api.ChargerEx interface
func (wb *PCElectricModbus) MaxCurrentMillis(current float64) error {
	// also guards the phase bit against overflow and rejects NaN
	if !(current >= pceMinCurrent && current <= pceMaxCurrent) {
		return fmt.Errorf("invalid current %.3g", current)
	}

	wb.mu.Lock()
	defer wb.mu.Unlock()

	return wb.update(uint16(current*1e3), wb.phases)
}

var _ api.CurrentLimiter = (*PCElectricModbus)(nil)

// GetMinMaxCurrent implements the api.CurrentLimiter interface
func (wb *PCElectricModbus) GetMinMaxCurrent() (float64, float64, error) {
	return pceMinCurrent, pceMaxCurrent, nil
}

// phases1p3p implements the api.PhaseSwitcher interface
func (wb *PCElectricModbus) phases1p3p(phases int) error {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	return wb.update(wb.current, phases)
}

// getPhases implements the api.PhaseGetter interface
func (wb *PCElectricModbus) getPhases() (int, error) {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	return wb.phases, nil
}

// currentPower implements the api.Meter interface
func (wb *PCElectricModbus) currentPower() (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(pceRegPower, 1)
	if err != nil {
		return 0, err
	}

	return float64(encoding.Uint16(b)), nil
}

// totalEnergy implements the api.MeterEnergy interface
func (wb *PCElectricModbus) totalEnergy() (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(pceRegEnergy, 2)
	if err != nil {
		return 0, err
	}

	return float64(encoding.Uint32(b)) / 10, nil
}

// chargedEnergy implements the api.ChargeRater interface
func (wb *PCElectricModbus) chargedEnergy() (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(pceRegSessionEnergy, 1)
	if err != nil {
		return 0, err
	}

	return float64(encoding.Uint16(b)) / 100, nil
}

// currents implements the api.PhaseCurrents interface
func (wb *PCElectricModbus) currents() (float64, float64, float64, error) {
	return wb.phaseValues(pceRegCurrents, 1e3)
}

// voltages implements the api.PhaseVoltages interface
func (wb *PCElectricModbus) voltages() (float64, float64, float64, error) {
	return wb.phaseValues(pceRegVoltages, 10)
}

// phaseValues returns 3 sequential phase values
func (wb *PCElectricModbus) phaseValues(reg uint16, divider float64) (float64, float64, float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 3)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i := range res {
		res[i] = float64(encoding.Uint16(b[2*i:])) / divider
	}

	return res[0], res[1], res[2], nil
}

var _ api.Diagnosis = (*PCElectricModbus)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *PCElectricModbus) Diagnose() {
	if b, err := wb.conn.ReadHoldingRegisters(pceRegFirmware, 2); err == nil {
		fmt.Printf("\tFirmware: %s\n", b)
	}
	if b, err := wb.conn.ReadHoldingRegisters(pceRegHardware, 1); err == nil {
		fmt.Printf("\tHardware: %d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(pceRegPhaseAutoswitch, 1); err == nil {
		fmt.Printf("\tPhase autoswitch: %d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(pceRegChargingCurrent, 1); err == nil {
		fmt.Printf("\tCharging current: %d\n", encoding.Uint16(b))
	}
}
