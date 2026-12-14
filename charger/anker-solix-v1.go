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
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
)

// Anker SOLIX V1 Smart EV Charger Modbus Protocol V1.0.0
// The document lists a gain of 100 for currents and 1 for temperatures, firmware 1.0.6.6 uses 10 for both.

// AnkerSolixV1 charger implementation
type AnkerSolixV1 struct {
	log  *util.Logger
	conn *modbus.Connection
	curr uint16 // 0.1 A
}

const (
	// input registers
	ankerSolixV1RegModel        = 20001 // 10 regs string
	ankerSolixV1RegSerial       = 20011 // 12 regs string
	ankerSolixV1RegFirmware     = 20023 // 6 regs string
	ankerSolixV1RegHardware     = 20029 // 6 regs string
	ankerSolixV1RegRatedPower   = 20035 // int32 W
	ankerSolixV1RegRatedCurrent = 20039 // int32 A
	ankerSolixV1RegAlarms       = 20041 // 12 regs bit fields
	ankerSolixV1RegVoltages     = 20053 // 3x uint16 0.1 V
	ankerSolixV1RegCurrents     = 20059 // 3x uint16 0.1 A
	ankerSolixV1RegPowers       = 20062 // 3x uint32 W
	ankerSolixV1RegPower        = 20068 // uint32 W
	ankerSolixV1RegDuration     = 20082 // uint32 s
	ankerSolixV1RegEnergy       = 20084 // uint32 Wh
	ankerSolixV1RegPWM          = 20086 // uint16 1: enabled
	ankerSolixV1RegActivePhases = 20087 // uint16 1/3, followed by app charging mode, load balancing, solar charging
	ankerSolixV1RegCPState      = 20092 // uint16
	ankerSolixV1RegTemperatures = 20093 // 2x int16 0.1 °C
	ankerSolixV1RegStatus       = 20097 // uint16

	// holding registers
	ankerSolixV1RegCommand    = 21000 // uint16 1: start, 2: stop, reads 0
	ankerSolixV1RegMaxCurrent = 21001 // uint16 0.1 A, pauses below 6 A
	ankerSolixV1RegTimeout    = 21003 // uint16 s
	ankerSolixV1RegFallback   = 21004 // uint16 0.1 A, applied on communication timeout
	ankerSolixV1RegPhases     = 21005 // uint16 0: auto, 1: 1p, 2: 3p

	ankerSolixV1CmdStart = 1

	ankerSolixV1StatusPreparing     = 1
	ankerSolixV1StatusCharging      = 2
	ankerSolixV1StatusChargerPaused = 3
	ankerSolixV1StatusVehiclePaused = 4
	ankerSolixV1StatusCompleted     = 5
)

func init() {
	registry.AddCtx("anker-solix-v1", NewAnkerSolixV1FromConfig)
}

// NewAnkerSolixV1FromConfig creates an Anker SOLIX V1 charger from generic config
func NewAnkerSolixV1FromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := modbus.Settings{
		ID: 1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewAnkerSolixV1(ctx, cc)
}

// NewAnkerSolixV1 creates an Anker SOLIX V1 charger
func NewAnkerSolixV1(ctx context.Context, settings modbus.Settings) (*AnkerSolixV1, error) {
	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.NewLogger("anker-solix-v1")
	conn.Logger(log.TRACE)

	wb := &AnkerSolixV1{
		log:  log,
		conn: conn,
		curr: 60, // assume min current
	}

	b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegTimeout, 1)
	if err != nil {
		return nil, fmt.Errorf("timeout: %w", err)
	}

	// any request resets the communication timeout, after which the charger falls back to 21004
	if timeout := time.Duration(binary.BigEndian.Uint16(b)) * time.Second; timeout > 0 {
		go wb.heartbeat(ctx, timeout/2)
	}

	return wb, nil
}

func (wb *AnkerSolixV1) heartbeat(ctx context.Context, interval time.Duration) {
	for tick := time.Tick(interval); ; {
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}

		if _, err := wb.status(); err != nil {
			wb.log.ERROR.Println("heartbeat:", err)
		}
	}
}

// status reads the charging status
func (wb *AnkerSolixV1) status() (uint16, error) {
	b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegStatus, 1)
	if err != nil {
		return 0, err
	}

	return binary.BigEndian.Uint16(b), nil
}

// Status implements the api.Charger interface
func (wb *AnkerSolixV1) Status() (api.ChargeStatus, error) {
	b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegCPState, 1)
	if err != nil {
		return api.StatusNone, err
	}

	switch s := binary.BigEndian.Uint16(b); s {
	case 0: // A
		return api.StatusA, nil
	case 3, 4, 5, 8: // B1, B2, C1, D1: C1 and D1 have no PWM, vehicle cannot charge
		return api.StatusB, nil
	case 6, 9: // C2, D2
		return api.StatusC, nil
	default: // 7: error, 10: E, 11: F
		return api.StatusNone, fmt.Errorf("invalid status: %d", s)
	}
}

// Enabled implements the api.Charger interface
func (wb *AnkerSolixV1) Enabled() (bool, error) {
	s, err := wb.status()
	if err != nil {
		return false, err
	}

	// without a running session the charger waits for a start command
	switch s {
	case ankerSolixV1StatusCharging, ankerSolixV1StatusChargerPaused, ankerSolixV1StatusVehiclePaused:
	default:
		return false, nil
	}

	b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegMaxCurrent, 1)
	if err != nil {
		return false, err
	}

	if binary.BigEndian.Uint16(b) != 0 {
		return true, nil
	}

	// the charger keeps PWM on for a few seconds after a zero current setpoint
	b, err = wb.conn.ReadInputRegisters(ankerSolixV1RegPWM, 1)
	if err != nil {
		return false, err
	}

	return binary.BigEndian.Uint16(b) == 1, nil
}

// Enable implements the api.Charger interface
func (wb *AnkerSolixV1) Enable(enable bool) error {
	if !enable {
		// zero current pauses without ending the session, a stop command would reset session energy
		_, err := wb.conn.WriteSingleRegister(ankerSolixV1RegMaxCurrent, 0)
		return err
	}

	s, err := wb.status()
	if err != nil {
		return err
	}

	if _, err := wb.conn.WriteSingleRegister(ankerSolixV1RegMaxCurrent, wb.curr); err != nil {
		return err
	}

	// a new session waits for a start command
	if s == ankerSolixV1StatusPreparing || s == ankerSolixV1StatusCompleted {
		_, err = wb.conn.WriteSingleRegister(ankerSolixV1RegCommand, ankerSolixV1CmdStart)
	}

	return err
}

// MaxCurrent implements the api.Charger interface
func (wb *AnkerSolixV1) MaxCurrent(current int64) error {
	return wb.MaxCurrentMillis(float64(current))
}

var _ api.ChargerEx = (*AnkerSolixV1)(nil)

// MaxCurrentMillis implements the api.ChargerEx interface
func (wb *AnkerSolixV1) MaxCurrentMillis(current float64) error {
	if math.IsNaN(current) || current < 6 || current*10 > math.MaxUint16 {
		return fmt.Errorf("invalid current %.1f", current)
	}

	curr := uint16(math.Round(current * 10))

	_, err := wb.conn.WriteSingleRegister(ankerSolixV1RegMaxCurrent, curr)
	if err == nil {
		wb.curr = curr
	}

	return err
}

var _ api.CurrentGetter = (*AnkerSolixV1)(nil)

// GetMaxCurrent implements the api.CurrentGetter interface
func (wb *AnkerSolixV1) GetMaxCurrent() (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegMaxCurrent, 1)
	if err != nil {
		return 0, err
	}

	return float64(binary.BigEndian.Uint16(b)) / 10, nil
}

var _ api.Meter = (*AnkerSolixV1)(nil)

// CurrentPower implements the api.Meter interface
func (wb *AnkerSolixV1) CurrentPower() (float64, error) {
	b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegPower, 2)
	if err != nil {
		return 0, err
	}

	return float64(binary.BigEndian.Uint32(b)), nil
}

var _ api.ChargeRater = (*AnkerSolixV1)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (wb *AnkerSolixV1) ChargedEnergy() (float64, error) {
	b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegEnergy, 2)
	if err != nil {
		return 0, err
	}

	return float64(binary.BigEndian.Uint32(b)) / 1e3, nil
}

var _ api.ChargeTimer = (*AnkerSolixV1)(nil)

// ChargeDuration implements the api.ChargeTimer interface
func (wb *AnkerSolixV1) ChargeDuration() (time.Duration, error) {
	b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegDuration, 2)
	if err != nil {
		return 0, err
	}

	return time.Duration(binary.BigEndian.Uint32(b)) * time.Second, nil
}

// getPhaseValues reads 3 sequential uint16 registers
func (wb *AnkerSolixV1) getPhaseValues(reg uint16, divider float64) (float64, float64, float64, error) {
	b, err := wb.conn.ReadInputRegisters(reg, 3)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i := range res {
		res[i] = float64(binary.BigEndian.Uint16(b[2*i:])) / divider
	}

	return res[0], res[1], res[2], nil
}

var _ api.PhaseCurrents = (*AnkerSolixV1)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *AnkerSolixV1) Currents() (float64, float64, float64, error) {
	return wb.getPhaseValues(ankerSolixV1RegCurrents, 10)
}

var _ api.PhaseVoltages = (*AnkerSolixV1)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *AnkerSolixV1) Voltages() (float64, float64, float64, error) {
	return wb.getPhaseValues(ankerSolixV1RegVoltages, 10)
}

var _ api.PhasePowers = (*AnkerSolixV1)(nil)

// Powers implements the api.PhasePowers interface
func (wb *AnkerSolixV1) Powers() (float64, float64, float64, error) {
	b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegPowers, 6)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i := range res {
		res[i] = float64(binary.BigEndian.Uint32(b[4*i:]))
	}

	return res[0], res[1], res[2], nil
}

var _ api.PhaseSwitcher = (*AnkerSolixV1)(nil)

// Phases1p3p implements the api.PhaseSwitcher interface
func (wb *AnkerSolixV1) Phases1p3p(phases int) error {
	// the charger pauses, switches and resumes by itself, also while charging
	u := uint16(1)
	if phases == 3 {
		u = 2
	}

	_, err := wb.conn.WriteSingleRegister(ankerSolixV1RegPhases, u)
	return err
}

var _ api.PhaseGetter = (*AnkerSolixV1)(nil)

// GetPhases implements the api.PhaseGetter interface
func (wb *AnkerSolixV1) GetPhases() (int, error) {
	b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegPhases, 1)
	if err != nil {
		return 0, err
	}

	switch u := binary.BigEndian.Uint16(b); u {
	case 1:
		return 1, nil
	case 2:
		return 3, nil
	default: // charger switches automatically
		return 0, api.ErrNotAvailable
	}
}

var _ api.Diagnosis = (*AnkerSolixV1)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *AnkerSolixV1) Diagnose() {
	for _, s := range []struct {
		name string
		reg  uint16
		len  uint16
	}{
		{"Model", ankerSolixV1RegModel, 10},
		{"Serial", ankerSolixV1RegSerial, 12},
		{"Firmware", ankerSolixV1RegFirmware, 6},
		{"Hardware", ankerSolixV1RegHardware, 6},
	} {
		if b, err := wb.conn.ReadInputRegisters(s.reg, s.len); err == nil {
			fmt.Printf("\t%s:\t%s\n", s.name, trimModbusString(b))
		}
	}
	if b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegRatedPower, 2); err == nil {
		fmt.Printf("\tRated power:\t%dW\n", int32(binary.BigEndian.Uint32(b)))
	}
	if b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegRatedCurrent, 2); err == nil {
		fmt.Printf("\tRated current:\t%dA\n", int32(binary.BigEndian.Uint32(b)))
	}
	if b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegAlarms, 12); err == nil {
		fmt.Printf("\tAlarms:\t%x\n", b)
	}
	if b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegActivePhases, 4); err == nil {
		fmt.Printf("\tActive phases:\t%d\n", binary.BigEndian.Uint16(b))
		fmt.Printf("\tCharging mode (app):\t%d\n", binary.BigEndian.Uint16(b[2:]))
		fmt.Printf("\tLoad balancing (app):\t%d\n", binary.BigEndian.Uint16(b[4:]))
		fmt.Printf("\tSolar charging (app):\t%d\n", binary.BigEndian.Uint16(b[6:]))
	}
	if b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegCPState, 1); err == nil {
		fmt.Printf("\tCP state:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadInputRegisters(ankerSolixV1RegTemperatures, 2); err == nil {
		fmt.Printf("\tRelay temperatures:\t%.1f°C %.1f°C\n",
			float64(int16(binary.BigEndian.Uint16(b)))/10, float64(int16(binary.BigEndian.Uint16(b[2:])))/10)
	}
	if s, err := wb.status(); err == nil {
		fmt.Printf("\tCharging status:\t%d\n", s)
	}
	if b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegMaxCurrent, 1); err == nil {
		fmt.Printf("\tMax current:\t%.1fA\n", float64(binary.BigEndian.Uint16(b))/10)
	}
	if b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegTimeout, 1); err == nil {
		fmt.Printf("\tCommunication timeout:\t%ds\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegFallback, 1); err == nil {
		fmt.Printf("\tFallback current:\t%.1fA\n", float64(binary.BigEndian.Uint16(b))/10)
	}
	if b, err := wb.conn.ReadHoldingRegisters(ankerSolixV1RegPhases, 1); err == nil {
		fmt.Printf("\tPhase setting:\t%d\n", binary.BigEndian.Uint16(b))
	}
}
