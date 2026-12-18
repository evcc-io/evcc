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
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/volkszaehler/mbmd/encoding"
)

// Schneider charger implementation
type Schneider struct {
	log   *util.Logger
	conn  *modbus.Connection
	curr  uint16
	read  func(address, quantity uint16) ([]byte, error)
	write func(address, value uint16) error
}

const (
	schneiderRegEvState             = 1
	schneiderRegOcppStatus          = 150
	schneiderRegEvPresence          = 1150
	schneiderRegCurrents            = 2999
	schneiderRegVoltages            = 3027
	schneiderRegPower               = 3059
	schneiderRegEnergy              = 3203
	schneiderRegLifebit             = 4000
	schneiderRegSetCommand          = 4001
	schneiderRegCommandStatus       = 4002
	schneiderRegSetPoint            = 4004
	schneiderRegChargingTime        = 4007
	schneiderRegSessionChargingTime = 4009
	schneiderRegLastStopCause       = 4011

	schneiderDisabled   = uint16(0)
	schneiderMaxCurrent = uint16(32)
)

func init() {
	registry.AddCtx("schneider-v3", NewSchneiderV3FromConfig)
}

// EVlink Pro AC: GEX1969300 (FC03/FC06)
// Charge Pro:    NAT3046700 (FC04/FC16)

// NewSchneiderV3FromConfig creates a Schneider charger from generic config
func NewSchneiderV3FromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := modbus.TcpSettings{
		ID: 255,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewSchneiderV3(ctx, cc)
}

// NewSchneiderV3 creates Schneider charger
func NewSchneiderV3(ctx context.Context, settings modbus.TcpSettings) (api.Charger, error) {
	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	log := util.NewLogger("schneider")
	conn.Logger(log.TRACE)

	wb := &Schneider{
		log:  log,
		conn: conn,
		curr: 6,
	}

	// Charge Pro rejects FC03 with an exception, other errors must not switch protocols
	b, err := wb.conn.ReadHoldingRegisters(schneiderRegSetPoint, 1)
	switch {
	case err == nil:
		wb.log.DEBUG.Println("using EVlink Pro protocol (FC03/FC06)")

		wb.read = wb.conn.ReadHoldingRegisters
		wb.write = func(address, value uint16) error {
			_, err := wb.conn.WriteSingleRegister(address, value)
			return err
		}

	case modbus.IsException(err):
		b2, err2 := wb.conn.ReadInputRegisters(schneiderRegSetPoint, 1)
		if err2 != nil {
			return nil, fmt.Errorf("current limit: %w", errors.Join(err, err2))
		}
		b = b2

		wb.log.DEBUG.Println("using Charge Pro protocol (FC04/FC16)")

		wb.read = wb.conn.ReadInputRegisters
		wb.write = func(address, value uint16) error {
			b := make([]byte, 2)
			binary.BigEndian.PutUint16(b, value)
			_, err := wb.conn.WriteMultipleRegisters(address, 1, b)
			return err
		}

	default:
		return nil, fmt.Errorf("current limit: %w", err)
	}

	// setpoint is 99 (unlimited) after charger startup, must not be restored by Enable
	if u := encoding.Uint16(b); u > wb.curr && u <= schneiderMaxCurrent {
		wb.curr = u
	}

	// heartbeat
	b, err = wb.read(schneiderRegLifebit, 1)
	if err != nil {
		return nil, fmt.Errorf("heartbeat timeout: %w", err)
	}
	if u := encoding.Uint16(b); u != 2 {
		go wb.heartbeat(ctx, 2*time.Second)
	}

	return wb, nil
}

func (wb *Schneider) heartbeat(ctx context.Context, timeout time.Duration) {
	for tick := time.Tick(timeout); ; {
		select {
		case <-tick:
		case <-ctx.Done():
			return
		}

		if err := wb.write(schneiderRegLifebit, 1); err != nil {
			wb.log.ERROR.Println("heartbeat:", err)
		}
	}
}

// Status implements the api.Charger interface
func (wb *Schneider) Status() (api.ChargeStatus, error) {
	b, err := wb.read(schneiderRegEvState, 1)
	if err != nil {
		return api.StatusNone, err
	}

	s := encoding.Uint16(b)

	switch s {
	case 0, 1, 2, 6:
		return api.StatusA, nil
	case 3, 4, 5, 7:
		return api.StatusB, nil
	case 8, 9:
		return api.StatusC, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", s)
	}
}

// Enabled implements the api.Charger interface
func (wb *Schneider) Enabled() (bool, error) {
	b, err := wb.read(schneiderRegSetPoint, 1)
	if err != nil {
		return false, err
	}

	return encoding.Uint16(b) != schneiderDisabled, nil
}

// Enable implements the api.Charger interface
func (wb *Schneider) Enable(enable bool) error {
	u := schneiderDisabled
	if enable {
		u = wb.curr
	}

	return wb.write(schneiderRegSetPoint, u)
}

// MaxCurrent implements the api.Charger interface
func (wb *Schneider) MaxCurrent(current int64) error {
	err := wb.write(schneiderRegSetPoint, uint16(current))
	if err == nil {
		wb.curr = uint16(current)
	}

	return err
}

var _ api.CurrentGetter = (*Schneider)(nil)

// GetMaxCurrent implements the api.CurrentGetter interface
func (wb *Schneider) GetMaxCurrent() (float64, error) {
	b, err := wb.read(schneiderRegSetPoint, 1)
	if err != nil {
		return 0, err
	}

	// undefined setpoint (99) means unlimited
	return float64(min(encoding.Uint16(b), schneiderMaxCurrent)), nil
}

// schneiderFloat decodes a float register pair, treating non-finite values as zero
func schneiderFloat(b []byte) float64 {
	f := float64(encoding.Float32LswFirst(b))
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}

	return f
}

// CurrentPower implements the api.Meter interface
func (wb *Schneider) CurrentPower() (float64, error) {
	b, err := wb.read(schneiderRegPower, 2)
	if err != nil {
		return 0, err
	}

	return schneiderFloat(b) * 1e3, nil
}

var _ api.MeterEnergy = (*Schneider)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (wb *Schneider) TotalEnergy() (float64, error) {
	b, err := wb.read(schneiderRegEnergy, 4)
	if err != nil {
		return 0, err
	}

	return float64(encoding.Uint64LswFirst(b)) / 1e3, nil
}

var _ api.PhaseCurrents = (*Schneider)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *Schneider) Currents() (float64, float64, float64, error) {
	return wb.getPhaseValues(schneiderRegCurrents)
}

var _ api.PhaseVoltages = (*Schneider)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *Schneider) Voltages() (float64, float64, float64, error) {
	return wb.getPhaseValues(schneiderRegVoltages)
}

// getPhaseValues returns 3 sequential phase values
func (wb *Schneider) getPhaseValues(reg uint16) (float64, float64, float64, error) {
	b, err := wb.read(reg, 6)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i := range res {
		res[i] = schneiderFloat(b[4*i:])
	}

	return res[0], res[1], res[2], nil
}

var _ api.ChargeTimer = (*Schneider)(nil)

// ChargeDuration implements the api.ChargeTimer interface
func (wb *Schneider) ChargeDuration() (time.Duration, error) {
	b, err := wb.read(schneiderRegSessionChargingTime, 2)
	if err != nil {
		return 0, err
	}

	return time.Duration(encoding.Uint32LswFirst(b)) * time.Second, nil
}

var _ api.Diagnosis = (*Schneider)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *Schneider) Diagnose() {
	if b, err := wb.read(schneiderRegEvState, 1); err == nil {
		fmt.Printf("\tevState:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.read(schneiderRegOcppStatus, 1); err == nil {
		fmt.Printf("\tOCPP Status:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.read(schneiderRegEvPresence, 1); err == nil {
		fmt.Printf("\tevPresence:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.read(schneiderRegLifebit, 1); err == nil {
		fmt.Printf("\tLifebit:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.read(schneiderRegSetCommand, 1); err == nil {
		fmt.Printf("\tSet command:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.read(schneiderRegCommandStatus, 2); err == nil {
		fmt.Printf("\tCommand status:\t\t%d\n", encoding.Uint32LswFirst(b))
	}
	if b, err := wb.read(schneiderRegSetPoint, 1); err == nil {
		fmt.Printf("\tSet Point:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.read(schneiderRegLastStopCause, 1); err == nil {
		fmt.Printf("\tLast stop cause:\t%d\n", encoding.Uint16(b))
	}
}
