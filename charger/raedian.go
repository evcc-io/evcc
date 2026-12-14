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
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
)

// https://api.library.loxone.com/downloader/file/2425/Modbus%20Protocol%20RAEDIAN%20AC%20Wallbox%20v0.3.pdf

// register layout of ABB Terra AC shifted by 0x4000
// https://library.e.abb.com/public/982c2befa2734d259e66d76fa4a7ba77/ABB_Terra_AC_Charger_ModbusCommunication_v1.11.pdf

// Raedian charger implementation
type Raedian struct {
	log        *util.Logger
	conn       *modbus.Connection
	curr       uint32 // mA
	noReadback bool
}

const (
	raedianRegSerial        = 0x8000 // 4 regs RO
	raedianRegFirmware      = 0x8004 // uint32 RO
	raedianRegMaxRated      = 0x8006 // uint32 RO mA user settable
	raedianRegErrorCode     = 0x8008 // uint32 RO
	raedianRegSocketLock    = 0x800A // uint32 RO
	raedianRegStatus        = 0x800C // uint32 RO ENUM
	raedianRegCurrentLimit  = 0x800E // uint32 RO mA
	raedianRegCurrents      = 0x8010 // uint32 RO mA
	raedianRegVoltages      = 0x8016 // uint32 RO 0.1V
	raedianRegPower         = 0x801C // uint32 RO W
	raedianRegChargedEnergy = 0x801E // uint32 RO Wh
	raedianRegTimeout       = 0x8020 // uint16 RO s
	raedianRegReadback      = 0x8022 // uint32 RO mA limit set by Modbus
	raedianRegFallback      = 0x8024 // uint16 RO A
	raedianRegMaxCurrent    = 0x8100 // uint32 WO mA
	raedianRegPhases        = 0x8102 // uint16 WO
	raedianRegStartStop     = 0x8105 // uint16 WO 0=start, 1=stop
)

func init() {
	registry.AddCtx("raedian", NewRaedianFromConfig)
}

// NewRaedianFromConfig creates a Raedian charger from generic config
func NewRaedianFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := modbus.Settings{
		ID: 1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewRaedian(ctx, cc)
}

// NewRaedian creates Raedian charger
func NewRaedian(ctx context.Context, settings modbus.Settings) (*Raedian, error) {
	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.NewLogger("raedian")
	conn.Logger(log.TRACE)

	wb := &Raedian{
		log:  log,
		conn: conn,
		curr: 6000, // assume min current
	}

	go wb.heartbeat(ctx)

	return wb, nil
}

func (wb *Raedian) heartbeat(ctx context.Context) {
	for tick := time.Tick(30 * time.Second); ; {
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}

		if _, err := wb.state(); err != nil {
			wb.log.ERROR.Println("heartbeat:", err)
		}
	}
}

// state reads the charging state
func (wb *Raedian) state() (byte, error) {
	b, err := wb.conn.ReadHoldingRegisters(raedianRegStatus, 2)
	if err != nil {
		return 0, err
	}

	// Register layout: A3 A2 A1 A0 (big-endian)
	// A1 (b[2]): Bit7 = current limit flag, Bits 6~0 = charging state

	// Bit 6~0
	// 0x00: State A: Idle
	// 0x01: State B1: EV Plug in, pending authorization
	// 0x02: State B2: EV Plug in, EVSE ready for charging(PWM)
	// 0x03: State C1: EV Ready for charge, S2 closed(no PWM)
	// 0x04: State C2: Charging Contact closed, energy delivering.
	// 0x05: Other
	return b[2] & 0x7F, nil
}

// Status implements the api.Charger interface
func (wb *Raedian) Status() (api.ChargeStatus, error) {
	state, err := wb.state()
	if err != nil {
		return api.StatusNone, err
	}

	switch state {
	case 0x00:
		return api.StatusA, nil
	case 0x01, 0x02, 0x03: // C1 has no PWM, vehicle cannot charge
		return api.StatusB, nil
	case 0x04:
		return api.StatusC, nil
	case 0x05: // session stopped
		b, err := wb.conn.ReadHoldingRegisters(raedianRegSocketLock, 2)
		if err != nil {
			return api.StatusNone, err
		}
		if binary.BigEndian.Uint32(b) >= 0x0101 {
			return api.StatusB, nil
		}
		return api.StatusA, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %#x", state)
	}
}

var _ api.StatusReasoner = (*Raedian)(nil)

// StatusReason implements the api.StatusReasoner interface
func (wb *Raedian) StatusReason() (api.Reason, error) {
	state, err := wb.state()
	if err != nil {
		return api.ReasonUnknown, err
	}

	if state != 0x01 {
		return api.ReasonUnknown, nil
	}

	// B1 (no PWM) is also reported while the effective limit pauses charging
	limit, err := wb.readCurrent(raedianRegCurrentLimit)
	if err != nil || limit < 6000 {
		return api.ReasonUnknown, err
	}

	return api.ReasonWaitingForAuthorization, nil
}

// Enabled implements the api.Charger interface
func (wb *Raedian) Enabled() (bool, error) {
	if !wb.noReadback {
		curr, err := wb.readCurrent(raedianRegReadback)
		if err == nil {
			return curr != 0, nil
		}
		if !modbus.IsException(err) {
			return false, err
		}

		wb.log.DEBUG.Println("current limit readback not supported, using effective limit")
		wb.noReadback = true
	}

	curr, err := wb.readCurrent(raedianRegCurrentLimit)
	return curr != 0, err
}

// readCurrent reads a current register in mA
func (wb *Raedian) readCurrent(reg uint16) (uint32, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 2)
	if err != nil {
		return 0, err
	}

	return binary.BigEndian.Uint32(b), nil
}

// Enable implements the api.Charger interface
func (wb *Raedian) Enable(enable bool) error {
	var cur uint32
	if enable {
		cur = wb.curr
	}

	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, cur)

	_, err := wb.conn.WriteMultipleRegisters(raedianRegMaxCurrent, 2, b)
	return err
}

// MaxCurrent implements the api.Charger interface
func (wb *Raedian) MaxCurrent(current int64) error {
	return wb.MaxCurrentMillis(float64(current))
}

var _ api.ChargerEx = (*Raedian)(nil)

// MaxCurrentMillis implements the api.ChargerEx interface
func (wb *Raedian) MaxCurrentMillis(current float64) error {
	if current < 6 {
		return fmt.Errorf("invalid current %.1f", current)
	}

	curr := uint32(current * 1000) // convert A to mA

	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, curr)

	_, err := wb.conn.WriteMultipleRegisters(raedianRegMaxCurrent, 2, b)
	if err == nil {
		wb.curr = curr
	}

	return err
}

var _ api.Meter = (*Raedian)(nil)

// CurrentPower implements the api.Meter interface
func (wb *Raedian) CurrentPower() (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(raedianRegPower, 2)
	if err != nil {
		return 0, err
	}

	return float64(binary.BigEndian.Uint32(b)), nil
}

var _ api.ChargeRater = (*Raedian)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (wb *Raedian) ChargedEnergy() (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(raedianRegChargedEnergy, 2)
	if err != nil {
		return 0, err
	}

	return float64(binary.BigEndian.Uint32(b)) / 1000, nil
}

// getPhaseValues reads 3 sequential uint32 registers in a single Modbus operation
func (wb *Raedian) getPhaseValues(reg uint16, divider float64) (float64, float64, float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 6)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i := range res {
		res[i] = float64(binary.BigEndian.Uint32(b[4*i:])) / divider
	}

	return res[0], res[1], res[2], nil
}

var _ api.PhaseCurrents = (*Raedian)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *Raedian) Currents() (float64, float64, float64, error) {
	return wb.getPhaseValues(raedianRegCurrents, 1e3)
}

var _ api.PhaseVoltages = (*Raedian)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *Raedian) Voltages() (float64, float64, float64, error) {
	return wb.getPhaseValues(raedianRegVoltages, 10)
}

var _ api.PhaseSwitcher = (*Raedian)(nil)

// Phases1p3p implements the api.PhaseSwitcher interface
func (wb *Raedian) Phases1p3p(phases int) error {
	u := uint16(0x01)
	if phases == 3 {
		u = 0x02
	}

	_, err := wb.conn.WriteSingleRegister(raedianRegPhases, u)
	return err
}

var _ api.Diagnosis = (*Raedian)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *Raedian) Diagnose() {
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegSerial, 4); err == nil {
		fmt.Printf("\tSerial:\t%x\n", b)
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegFirmware, 2); err == nil {
		fmt.Printf("\tFirmware:\t%d.%d.%d\n", b[0], b[1], b[2])
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegMaxRated, 2); err == nil {
		fmt.Printf("\tMax current (user setting):\t%dmA\n", binary.BigEndian.Uint32(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegReadback, 2); err == nil {
		fmt.Printf("\tCurrent limit set by Modbus:\t%dmA\n", binary.BigEndian.Uint32(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegCurrentLimit, 2); err == nil {
		fmt.Printf("\tCharging current limit:\t%dmA\n", binary.BigEndian.Uint32(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegSocketLock, 2); err == nil {
		fmt.Printf("\tSocket lock state:\t%x\n", b)
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegStatus, 2); err == nil {
		fmt.Printf("\tStatus:\t%x\n", b)
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegTimeout, 1); err == nil {
		fmt.Printf("\tCommunication timeout:\t%ds\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegFallback, 1); err == nil {
		fmt.Printf("\tFallback limit:\t%dA\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(raedianRegErrorCode, 2); err == nil {
		fmt.Printf("\tError code:\t%x\n", binary.BigEndian.Uint32(b))
	}
}
