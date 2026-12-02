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
	"math"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/charger/ablevcc"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/sponsor"
)

// ABLevcc charger implementation for the pre-modbus ABL SURSUM EVCC controller
// https://web.archive.org/web/20160122105853/http://www.abl-sursum.com/global/downloads/bedienungsanleitungen/EVCC.pdf
type ABLevcc struct {
	implement.Caps
	conn    *ablevcc.Connection
	addr    uint8
	curr    int // duty cycle in 0.1% steps
	maxA    float64
	enabled bool
}

const (
	ablEvccPwmMin      = 80  // 8.0%, lower end of the signalling range
	ablEvccPwmMax      = 970 // 97.0%, upper end of the signalling range
	ablEvccPwmDisabled = 999 // charging not allowed

	ablEvccMinCurrent = 6
	ablEvccMaxCurrent = 80

	// CP voltage ADC reading between 9V (EV connected, ~530) and 12V (no EV, ~718)
	ablEvccCpUnplugged = 620
)

// ablEvccStatus maps the device state machine to the charge status. The status
// is mapped directly since api.ChargeStatusString only evaluates the first
// character and would return both a status and an error for the error states.
var ablEvccStatus = map[int]api.ChargeStatus{
	0:  api.StatusA, // A  Available - waiting for EV
	17: api.StatusA, // A' Unavailable - CP off, EV detection disabled
	4:  api.StatusB, // B2 SuspendedEV - enabled, waiting for charge request
	9:  api.StatusB, // B' SuspendedEV - charging stopped by EV
	12: api.StatusB, // B1 SuspendedEVSE - halted by bBreakCharge (undocumented)
	13: api.StatusB, // B1 SuspendedEVSE - EV detected
	5:  api.StatusC, // C  Charging
	6:  api.StatusC, // D  Charging with ventilation
}

func init() {
	registry.AddCtx("abl-evcc", NewABLevccFromConfig)
}

// NewABLevccFromConfig creates an ABL EVCC charger from generic config
func NewABLevccFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := struct {
		Device  string
		URI     string
		Address uint8
		Timeout time.Duration
	}{
		Address: 1,
		Timeout: ablevcc.Timeout,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewABLevcc(ctx, cc.Device, cc.URI, cc.Address, cc.Timeout)
}

// NewABLevcc creates an ABL EVCC charger
func NewABLevcc(ctx context.Context, device, uri string, addr uint8, timeout time.Duration) (_ api.Charger, err error) {
	if addr < 1 || addr > 8 {
		return nil, fmt.Errorf("invalid address: %d", addr)
	}

	// keep before connecting- the template test instantiates every template
	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.NewLogger("abl-evcc")

	// release the shared connection if the charger cannot be created
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		if err != nil {
			cancel()
		}
	}()

	conn, err := ablevcc.Instance(ctx, log, device, uri, timeout)
	if err != nil {
		return nil, err
	}

	wb := &ABLevcc{
		Caps: implement.New(),
		conn: conn,
		addr: addr,
		curr: ablEvccPwm(ablEvccMinCurrent),
		maxA: ablEvccMaxCurrent,
	}

	// verify device presence
	if _, err := conn.Transact(addr, ablevcc.CmdFirmware, ""); err != nil {
		return nil, fmt.Errorf("firmware: %w", err)
	}

	// the available current is limited by the module's default current
	if v, err := wb.get(ablevcc.CmdGetDefault); err == nil {
		wb.maxA = ablEvccCurrent(v)
		implement.Has(wb, implement.CurrentLimiter(wb.getMinMaxCurrent))
	}

	if wb.enabled, err = wb.Enabled(); err != nil {
		return nil, err
	}

	return wb, nil
}

// ablEvccCurrent converts a duty cycle in 0.1% steps into the signalled current
// according to IEC 61851-1 table A.8
func ablEvccCurrent(pwm int) float64 {
	d := float64(pwm) / 10

	switch {
	case d < 10:
		return ablEvccMinCurrent
	case d <= 85:
		return d * 0.6
	case d <= 96:
		return (d - 64) * 2.5
	default:
		return ablEvccMaxCurrent
	}
}

// ablEvccPwm converts a current into a duty cycle in 0.1% steps
func ablEvccPwm(current float64) int {
	current = min(max(current, ablEvccMinCurrent), ablEvccMaxCurrent)

	switch {
	case current <= 51:
		return int(math.Round(current / 0.06))
	case current < 52.75:
		return 850 // gap between both duty cycle ranges, limit to 51A
	default:
		return int(math.Round((current/2.5 + 64) * 10))
	}
}

func (wb *ABLevcc) get(cmd uint8) (int, error) {
	return wb.conn.Int(wb.addr, cmd, "")
}

func (wb *ABLevcc) setPwm(pwm int) error {
	_, err := wb.conn.Transact(wb.addr, ablevcc.CmdSetPwm, fmt.Sprintf("%04d", pwm))
	return err
}

// Status implements the api.Charger interface
func (wb *ABLevcc) Status() (api.ChargeStatus, error) {
	v, err := wb.get(ablevcc.CmdStatus)
	if err != nil {
		return api.StatusNone, err
	}

	status, ok := ablEvccStatus[v]
	if !ok {
		return api.StatusNone, fmt.Errorf("invalid status: %04d", v)
	}

	switch status {
	case api.StatusB:
		// with bBreakCharge set the state remains B1 after the EV has been unplugged
		if v == 12 {
			cp, err := wb.get(ablevcc.CmdCpVoltage)
			if err != nil {
				return api.StatusNone, err
			}

			if cp > ablEvccCpUnplugged {
				return api.StatusA, nil
			}
		}

	case api.StatusC:
		// after stopping the module keeps reporting C for minutes until the EV ends the session
		pwm, err := wb.get(ablevcc.CmdGetPwm)
		if err != nil {
			return api.StatusNone, err
		}

		if pwm == ablEvccPwmDisabled {
			return api.StatusB, nil
		}
	}

	return status, nil
}

// Enabled implements the api.Charger interface
func (wb *ABLevcc) Enabled() (bool, error) {
	v, err := wb.get(ablevcc.CmdGetBreak)
	if err != nil {
		return false, err
	}

	wb.enabled = v == 0

	return wb.enabled, nil
}

// Enable implements the api.Charger interface
func (wb *ABLevcc) Enable(enable bool) error {
	if enable {
		// apply the current before releasing the state machine
		if err := wb.setPwm(wb.curr); err != nil {
			return err
		}

		if _, err := wb.conn.Transact(wb.addr, ablevcc.CmdClearBreak, ""); err != nil {
			return err
		}

		wb.enabled = true

		return nil
	}

	// the break flag keeps a newly connected EV waiting, but does not stop an ongoing charge
	if _, err := wb.conn.Transact(wb.addr, ablevcc.CmdSetBreak, ""); err != nil {
		return err
	}

	wb.enabled = false

	// the module only accepts the stop command while charging (C/D)
	if err := wb.setPwm(ablEvccPwmDisabled); err != nil {
		if errors.Is(err, ablevcc.ErrRejected) {
			return nil
		}
		return err
	}

	// some EVs remain in C at 0A after stopping, a short CP interruption returns them to B1
	return wb.interruptCp(5 * time.Second)
}

// MaxCurrent implements the api.Charger interface
func (wb *ABLevcc) MaxCurrent(current int64) error {
	return wb.MaxCurrentMillis(float64(current))
}

var _ api.ChargerEx = (*ABLevcc)(nil)

// MaxCurrentMillis implements the api.ChargerEx interface
func (wb *ABLevcc) MaxCurrentMillis(current float64) error {
	if current < ablEvccMinCurrent {
		return fmt.Errorf("invalid current %.1f", current)
	}

	pwm := ablEvccPwm(min(current, wb.maxA))

	// don't lift the charging block while disabled
	if wb.enabled {
		if err := wb.setPwm(pwm); err != nil {
			return err
		}
	}

	wb.curr = pwm

	return nil
}

var _ api.CurrentGetter = (*ABLevcc)(nil)

// GetMaxCurrent implements the api.CurrentGetter interface
func (wb *ABLevcc) GetMaxCurrent() (float64, error) {
	v, err := wb.get(ablevcc.CmdGetPwm)
	if err != nil {
		return 0, err
	}

	// outside of the signalling range the module does not offer any current
	if v < ablEvccPwmMin || v > ablEvccPwmMax {
		return 0, nil
	}

	return ablEvccCurrent(v), nil
}

// getMinMaxCurrent implements the api.CurrentLimiter interface
func (wb *ABLevcc) getMinMaxCurrent() (float64, float64, error) {
	return ablEvccMinCurrent, wb.maxA, nil
}

var _ api.Diagnosis = (*ABLevcc)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *ABLevcc) Diagnose() {
	if s, err := wb.conn.Transact(wb.addr, ablevcc.CmdFirmware, ""); err == nil {
		fmt.Printf("\tFirmware: %s\n", s)
	}
	if v, err := wb.get(ablevcc.CmdGetDefault); err == nil {
		fmt.Printf("\tMax. current: %.1fA\n", ablEvccCurrent(v))
	}
	if v, err := wb.get(ablevcc.CmdInputs); err == nil {
		fmt.Printf("\tEnable input: %t\n", v&1 != 0)
		fmt.Printf("\tLock input: %t\n", v&2 != 0)
	}
}

var _ api.Resurrector = (*ABLevcc)(nil)

// WakeUp implements the api.Resurrector interface
func (wb *ABLevcc) WakeUp() error {
	return wb.interruptCp(3 * time.Second)
}

// interruptCp switches the CP off (state A') for the given duration
func (wb *ABLevcc) interruptCp(d time.Duration) error {
	if _, err := wb.conn.Transact(wb.addr, ablevcc.CmdLock, ""); err != nil {
		return err
	}

	time.Sleep(d)

	_, err := wb.conn.Transact(wb.addr, ablevcc.CmdUnlock, "")

	return err
}
