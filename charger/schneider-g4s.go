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
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/volkszaehler/mbmd/encoding"
)

// schneiderG4SLimits are the current limits in A
type schneiderG4SLimits struct {
	min1p, min3p, max float64
}

// SchneiderG4S charger implementation
type SchneiderG4S struct {
	log     *util.Logger
	conn    *modbus.Connection
	curr    uint16
	meterG  func() ([]byte, error)
	limitsG func() (schneiderG4SLimits, error)
	phase1  atomic.Bool // single-phase charging detected, kept until disconnect
}

const (
	schneiderG4SRegCpwState      = 6
	schneiderG4SRegEvState       = 8
	schneiderG4SRegLastStopCause = 9
	schneiderG4SRegMaxCurrent    = 11 // hardware limit
	schneiderG4SRegCommandStatus = 20
	schneiderG4SRegChargingTime  = 30
	schneiderG4SRegSetCommand    = 150
	schneiderG4SRegSetPoint      = 301
	schneiderG4SRegMinCurrent1p  = 304 // single-phase load shedding floor
	schneiderG4SRegMinCurrent3p  = 305 // three-phase load shedding floor
	schneiderG4SRegCurrents      = 350
	schneiderG4SRegEnergy        = 356
	schneiderG4SRegPower         = 358
	schneiderG4SRegVoltages      = 366
	schneiderG4SRegLifebit       = 932

	schneiderG4SRegMeter    = schneiderG4SRegCurrents // start of meter block
	schneiderG4SMeterLength = 22

	schneiderG4SDisabled = uint16(0)
)

func init() {
	registry.AddCtx("schneider-g4s", NewSchneiderG4SFromConfig)
}

// NewSchneiderG4SFromConfig creates a Schneider EVlink G4 charger from generic config
func NewSchneiderG4SFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := modbus.TcpSettings{
		ID: 255,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewSchneiderG4S(ctx, cc)
}

// NewSchneiderG4S creates a Schneider EVlink G4 charger
func NewSchneiderG4S(ctx context.Context, settings modbus.TcpSettings) (api.Charger, error) {
	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	log := util.NewLogger("schneider-g4s")
	conn.Logger(log.TRACE)

	wb := &SchneiderG4S{
		log:  log,
		conn: conn,
		curr: 6,
	}

	// share a single bulk read of the meter block across all decoders
	wb.meterG = util.Cached(func() ([]byte, error) {
		return wb.conn.ReadHoldingRegisters(schneiderG4SRegMeter, schneiderG4SMeterLength)
	}, time.Second)

	// limits only change on commissioning but are evaluated multiple times per cycle
	wb.limitsG = util.Cached(wb.limits, time.Minute)

	// get initial state from charger
	b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegSetPoint, 1)
	if err != nil {
		return nil, fmt.Errorf("current limit: %w", err)
	}
	if u := encoding.Uint16(b); u > wb.curr {
		wb.curr = u
	}

	b, err = wb.conn.ReadHoldingRegisters(schneiderG4SRegLifebit, 1)
	if err != nil {
		return nil, fmt.Errorf("heartbeat timeout: %w", err)
	}
	if u := encoding.Uint16(b); u != 2 {
		go wb.heartbeat(ctx, 2*time.Second)
	}

	return wb, nil
}

func (wb *SchneiderG4S) heartbeat(ctx context.Context, timeout time.Duration) {
	for tick := time.Tick(timeout); ; {
		select {
		case <-tick:
		case <-ctx.Done():
			return
		}

		if _, err := wb.conn.WriteSingleRegister(schneiderG4SRegLifebit, 1); err != nil {
			wb.log.ERROR.Println("heartbeat:", err)
		}
	}
}

// Status implements the api.Charger interface
func (wb *SchneiderG4S) Status() (api.ChargeStatus, error) {
	b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegEvState, 1)
	if err != nil {
		return api.StatusNone, err
	}

	s := encoding.Uint16(b)

	switch s {
	case 0:
		wb.phase1.Store(false)
		return api.StatusA, nil
	case 1, 2:
		return api.StatusB, nil
	case 3, 4:
		return api.StatusC, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", s)
	}
}

// Enabled implements the api.Charger interface
func (wb *SchneiderG4S) Enabled() (bool, error) {
	b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegSetPoint, 1)
	if err != nil {
		return false, err
	}

	return encoding.Uint16(b) != schneiderG4SDisabled, nil
}

// Enable implements the api.Charger interface
func (wb *SchneiderG4S) Enable(enable bool) error {
	u := schneiderG4SDisabled
	if enable {
		u = wb.curr
	}

	_, err := wb.conn.WriteSingleRegister(schneiderG4SRegSetPoint, u)
	return err
}

// MaxCurrent implements the api.Charger interface
func (wb *SchneiderG4S) MaxCurrent(current int64) error {
	_, err := wb.conn.WriteSingleRegister(schneiderG4SRegSetPoint, uint16(current))
	if err == nil {
		wb.curr = uint16(current)
	}

	return err
}

var _ api.CurrentGetter = (*SchneiderG4S)(nil)

// GetMaxCurrent implements the api.CurrentGetter interface
func (wb *SchneiderG4S) GetMaxCurrent() (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegSetPoint, 1)
	if err != nil {
		return 0, err
	}

	return float64(encoding.Uint16(b)), nil
}

func (wb *SchneiderG4S) limits() (schneiderG4SLimits, error) {
	var res schneiderG4SLimits

	b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegMinCurrent1p, 2)
	if err != nil {
		return res, err
	}
	res.min1p = float64(encoding.Uint16(b))
	res.min3p = float64(encoding.Uint16(b[2:]))

	if b, err = wb.conn.ReadHoldingRegisters(schneiderG4SRegMaxCurrent, 1); err != nil {
		return res, err
	}
	res.max = float64(encoding.Uint16(b))

	return res, nil
}

// singlePhase returns true if the installation or the connected vehicle uses a single phase
func (wb *SchneiderG4S) singlePhase() (bool, error) {
	u1, u2, u3, err := wb.Voltages()
	if err != nil {
		return false, err
	}

	const minVoltage = 100
	if u1 >= minVoltage && u2 < minVoltage && u3 < minVoltage {
		return true, nil
	}

	i1, i2, i3, err := wb.Currents()
	if err != nil {
		return false, err
	}

	// L1 includes the consumption of the electronic board, charging is above 1A
	const minCurrent = 1
	switch {
	case i2 > minCurrent || i3 > minCurrent:
		wb.phase1.Store(false)
	case i1 > minCurrent:
		wb.phase1.Store(true)
	}

	return wb.phase1.Load(), nil
}

var _ api.CurrentLimiter = (*SchneiderG4S)(nil)

// GetMinMaxCurrent implements the api.CurrentLimiter interface
func (wb *SchneiderG4S) GetMinMaxCurrent() (float64, float64, error) {
	res, err := wb.limitsG()
	if err != nil {
		return 0, 0, err
	}

	phase1, err := wb.singlePhase()
	if err != nil {
		return 0, 0, err
	}

	// three-phase floor until single-phase charging is detected, the charger suspends below
	if phase1 {
		return res.min1p, res.max, nil
	}

	return res.min3p, res.max, nil
}

// meter returns the cached meter block starting at the given register
func (wb *SchneiderG4S) meter(reg uint16) ([]byte, error) {
	b, err := wb.meterG()
	if err != nil {
		return nil, err
	}

	return b[2*(reg-schneiderG4SRegMeter):], nil
}

// schneiderG4SFloat decodes a float register pair, treating non-finite values as zero
func schneiderG4SFloat(b []byte) float64 {
	f := float64(encoding.Float32(b))
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}

	return f
}

// CurrentPower implements the api.Meter interface
func (wb *SchneiderG4S) CurrentPower() (float64, error) {
	b, err := wb.meter(schneiderG4SRegPower)
	if err != nil {
		return 0, err
	}

	return schneiderG4SFloat(b) * 1e3, nil
}

var _ api.ChargeRater = (*SchneiderG4S)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (wb *SchneiderG4S) ChargedEnergy() (float64, error) {
	// station meter energy restarts at zero when a vehicle connects
	b, err := wb.meter(schneiderG4SRegEnergy)
	if err != nil {
		return 0, err
	}

	return float64(encoding.Uint32(b)) / 1e3, nil
}

var _ api.PhaseCurrents = (*SchneiderG4S)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *SchneiderG4S) Currents() (float64, float64, float64, error) {
	return wb.getPhaseValues(schneiderG4SRegCurrents)
}

var _ api.PhaseVoltages = (*SchneiderG4S)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *SchneiderG4S) Voltages() (float64, float64, float64, error) {
	return wb.getPhaseValues(schneiderG4SRegVoltages)
}

// getPhaseValues returns 3 sequential phase values
func (wb *SchneiderG4S) getPhaseValues(reg uint16) (float64, float64, float64, error) {
	b, err := wb.meter(reg)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i := range res {
		res[i] = schneiderG4SFloat(b[4*i:])
	}

	return res[0], res[1], res[2], nil
}

var _ api.ChargeTimer = (*SchneiderG4S)(nil)

// ChargeDuration implements the api.ChargeTimer interface
func (wb *SchneiderG4S) ChargeDuration() (time.Duration, error) {
	b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegChargingTime, 2)
	if err != nil {
		return 0, err
	}

	return time.Duration(encoding.Uint32(b)) * time.Second, nil
}

var _ api.Diagnosis = (*SchneiderG4S)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *SchneiderG4S) Diagnose() {
	if b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegCpwState, 1); err == nil {
		fmt.Printf("\tcpwState:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegEvState, 1); err == nil {
		fmt.Printf("\tevState:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegLastStopCause, 1); err == nil {
		fmt.Printf("\tLast stop cause:\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegCommandStatus, 1); err == nil {
		fmt.Printf("\tCommand status:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegSetCommand, 1); err == nil {
		fmt.Printf("\tSet command:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegSetPoint, 1); err == nil {
		fmt.Printf("\tSet Point:\t\t%d\n", encoding.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(schneiderG4SRegLifebit, 1); err == nil {
		fmt.Printf("\tLifebit:\t\t%d\n", encoding.Uint16(b))
	}
}
