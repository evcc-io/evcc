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
	"encoding/hex"
	"fmt"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
)

// Amperfied charger implementation
type Amperfied struct {
	implement.Caps
	log     *util.Logger
	conn    *modbus.Connection
	current uint16
	phases  int
	wakeup  bool

	switchStart    time.Time
	switchDuration time.Duration
	switchPending  bool // requested phases not yet confirmed by the charger
	switchAttempts int  // commands sent for the pending switch
}

const (
	ampRegLayoutVersion          = 4    // Input
	ampRegChargingState          = 5    // Input
	ampRegCurrents               = 6    // Input 6,7,8
	ampRegTemperature            = 9    // Input
	ampRegVoltages               = 10   // Input 10,11,12
	ampRegExternLock             = 13   // Input
	ampRegPower                  = 14   // Input
	ampRegEnergy                 = 17   // Input
	ampRegHwCurrentLimits        = 100  // Input 100,101: max, min in whole amperes
	ampRegTimeoutConfig          = 257  // Holding
	ampRegRemoteLock             = 259  // Holding
	ampRegAmpsConfig             = 261  // Holding
	ampRegFailSafeConfig         = 262  // Holding
	ampRegPhaseSwitchControl     = 501  // Holding
	ampRegPhaseSwitchDuration    = 503  // Holding
	ampRegPhaseSwitchWaitingTime = 504  // Holding
	ampRegPhaseSwitchState       = 5001 // Input
	ampRegRfidUID                = 2002 // Input
)

// ampPhaseSwitchAttempts limits the commands per phase switch, as the charger ignores some of them
const ampPhaseSwitchAttempts = 4

func init() {
	registry.AddCtx("amperfied", NewAmperfiedFromConfig)
}

// NewAmperfiedFromConfig creates a Amperfied charger from generic config
func NewAmperfiedFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := struct {
		modbus.TcpSettings `mapstructure:",squash"`
		Phases1p3p         bool
	}{
		TcpSettings: modbus.TcpSettings{
			ID: 255,
		},
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewAmperfied(ctx, cc.TcpSettings, cc.Phases1p3p)
}

// NewAmperfied creates Amperfied charger
func NewAmperfied(ctx context.Context, settings modbus.TcpSettings, phases bool) (api.Charger, error) {
	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.NewLogger("amperfied")
	conn.Logger(log.TRACE)

	wb := &Amperfied{
		Caps:    implement.New(),
		log:     log,
		conn:    conn,
		current: 60, // assume min current
	}

	// get failsafe timeout from charger
	b, err := wb.conn.ReadHoldingRegisters(ampRegTimeoutConfig, 1)
	if err != nil {
		return nil, fmt.Errorf("failsafe timeout: %w", err)
	}
	if u := binary.BigEndian.Uint16(b); u > 0 {
		go wb.heartbeat(ctx, time.Duration(u)*time.Millisecond/2)
	}

	// hardware switch setting, read once
	if minCurrent, maxCurrent, err := wb.currentLimits(); err == nil && maxCurrent > 0 {
		implement.Has(wb, implement.CurrentLimiter(func() (float64, float64, error) {
			return minCurrent, maxCurrent, nil
		}))
	}

	if phases {
		// disable wallbox-side phase-switch waiting time, evcc maintains its own timers
		if b, err := wb.conn.ReadHoldingRegisters(ampRegPhaseSwitchWaitingTime, 1); err != nil {
			log.WARN.Printf("phase-switch waiting time: %v", err)
		} else if binary.BigEndian.Uint16(b) != 0 {
			if err := wb.set(ampRegPhaseSwitchWaitingTime, 0); err != nil {
				log.WARN.Printf("phase-switch waiting time: %v", err)
			}
		}

		implement.Has(wb, implement.PhaseSwitcher(wb.phases1p3p))
		implement.Has(wb, implement.PhaseGetter(wb.getPhases))
	}

	return wb, nil
}

func (wb *Amperfied) heartbeat(ctx context.Context, timeout time.Duration) {
	for tick := time.Tick(timeout); ; {
		select {
		case <-tick:
		case <-ctx.Done():
			return
		}

		if _, err := wb.Status(); err != nil {
			wb.log.ERROR.Println("heartbeat:", err)
		}
	}
}

func (wb *Amperfied) set(reg, val uint16) error {
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, val)

	_, err := wb.conn.WriteMultipleRegisters(reg, 1, b)

	return err
}

// Status implements the api.Charger interface
func (wb *Amperfied) Status() (api.ChargeStatus, error) {
	b, err := wb.conn.ReadInputRegisters(ampRegChargingState, 1)
	if err != nil {
		return api.StatusNone, err
	}

	sb := binary.BigEndian.Uint16(b)

	if sb != 10 {
		wb.wakeup = false
	}

	switch sb {
	case 2, 3:
		return api.StatusA, nil
	case 4, 5:
		return api.StatusB, nil
	case 6, 7:
		return api.StatusC, nil
	case 10:
		// ensure RemoteLock is disabled after wake-up
		b, err := wb.conn.ReadHoldingRegisters(ampRegRemoteLock, 1)
		if err != nil {
			return api.StatusNone, err
		}

		// unlock
		if binary.BigEndian.Uint16(b) != 1 {
			if err := wb.set(ampRegRemoteLock, 1); err != nil {
				return api.StatusNone, err
			}
		}

		// keep status B2 during wakeup
		if wb.wakeup {
			return api.StatusB, nil
		}

		fallthrough
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", sb)
	}
}

// Enabled implements the api.Charger interface
func (wb *Amperfied) Enabled() (bool, error) {
	b, err := wb.conn.ReadHoldingRegisters(ampRegAmpsConfig, 1)
	if err != nil {
		return false, err
	}

	cur := binary.BigEndian.Uint16(b)

	enabled := cur != 0
	if enabled {
		wb.current = cur
	}

	return enabled, nil
}

// Enable implements the api.Charger interface
func (wb *Amperfied) Enable(enable bool) error {
	var cur uint16
	if enable {
		cur = wb.current
	}

	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, cur)

	if _, err := wb.conn.WriteMultipleRegisters(ampRegAmpsConfig, 1, b); err != nil {
		return err
	}

	if enable {
		// enabling gives an ignored command another chance before charging starts
		wb.switchAttempts = 0

		if err := wb.applyPendingPhases(); err != nil {
			wb.log.WARN.Printf("deferred phase switch: %v", err)
		}
	}

	return nil
}

// MaxCurrent implements the api.Charger interface
func (wb *Amperfied) MaxCurrent(current int64) error {
	return wb.MaxCurrentMillis(float64(current))
}

var _ api.ChargerEx = (*Amperfied)(nil)

// MaxCurrentMillis implements the api.ChargerEx interface
func (wb *Amperfied) MaxCurrentMillis(current float64) error {
	if current < 6 {
		return fmt.Errorf("invalid current %.1f", current)
	}

	curr := uint16(10 * current)

	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, curr)

	_, err := wb.conn.WriteMultipleRegisters(ampRegAmpsConfig, 1, b)
	if err == nil {
		wb.current = curr
	}

	return err
}

// currentLimits reads the hardware min and max current
func (wb *Amperfied) currentLimits() (float64, float64, error) {
	b, err := wb.conn.ReadInputRegisters(ampRegHwCurrentLimits, 2)
	if err != nil {
		return 0, 0, err
	}

	return float64(binary.BigEndian.Uint16(b[2:])), float64(binary.BigEndian.Uint16(b)), nil
}

var _ api.Meter = (*Amperfied)(nil)

// CurrentPower implements the api.Meter interface
func (wb *Amperfied) CurrentPower() (float64, error) {
	b, err := wb.conn.ReadInputRegisters(ampRegPower, 1)
	if err != nil {
		return 0, err
	}

	return float64(binary.BigEndian.Uint16(b)), nil
}

var _ api.MeterEnergy = (*Amperfied)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (wb *Amperfied) TotalEnergy() (float64, error) {
	b, err := wb.conn.ReadInputRegisters(ampRegEnergy, 2)
	if err != nil {
		return 0, err
	}

	return float64(binary.BigEndian.Uint32(b)) / 1e3, nil
}

// getPhaseValues returns 3 sequential register values
func (wb *Amperfied) getPhaseValues(reg uint16, divider float64) (float64, float64, float64, error) {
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

var _ api.PhaseCurrents = (*Amperfied)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *Amperfied) Currents() (float64, float64, float64, error) {
	return wb.getPhaseValues(ampRegCurrents, 10)
}

var _ api.PhaseVoltages = (*Amperfied)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *Amperfied) Voltages() (float64, float64, float64, error) {
	return wb.getPhaseValues(ampRegVoltages, 1)
}

var _ api.Identifier = (*Amperfied)(nil)

// Identify implements the api.Identifier interface
func (wb *Amperfied) Identify() ([]string, error) {
	b, err := wb.conn.ReadInputRegisters(ampRegRfidUID, 6)
	if err != nil {
		return nil, err
	}

	return []string{hex.EncodeToString(b)}, nil
}

var _ api.Diagnosis = (*Amperfied)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *Amperfied) Diagnose() {
	if b, err := wb.conn.ReadInputRegisters(ampRegLayoutVersion, 1); err == nil {
		u := binary.BigEndian.Uint16(b)
		fmt.Printf("Layout Version:\t%d.%d.%d\n", u>>8, u>>4&0xf, u&0xf)
	}
	if b, err := wb.conn.ReadInputRegisters(ampRegTemperature, 1); err == nil {
		fmt.Printf("Temperature:\t%.1fC\n", float64(int16(binary.BigEndian.Uint16(b)))/10)
	}
	if minCurrent, maxCurrent, err := wb.currentLimits(); err == nil {
		fmt.Printf("HW Current:\t%.0f-%.0fA\n", minCurrent, maxCurrent)
	}
	if b, err := wb.conn.ReadHoldingRegisters(ampRegTimeoutConfig, 1); err == nil {
		fmt.Printf("Timeout:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadInputRegisters(ampRegExternLock, 1); err == nil {
		fmt.Printf("Extern Lock:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(ampRegRemoteLock, 1); err == nil {
		fmt.Printf("Remote Lock:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(ampRegFailSafeConfig, 1); err == nil {
		fmt.Printf("FailSafe:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(ampRegAmpsConfig, 1); err == nil {
		fmt.Printf("Amps Config:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(ampRegPhaseSwitchDuration, 1); err == nil {
		fmt.Printf("Phase Switch Duration:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(ampRegPhaseSwitchWaitingTime, 1); err == nil {
		fmt.Printf("Phase Switch Waiting Time:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadInputRegisters(ampRegPhaseSwitchState, 1); err == nil {
		fmt.Printf("Phase Switch State:\t%d\n", binary.BigEndian.Uint16(b))
	}
}

var _ api.Resurrector = (*Amperfied)(nil)

// WakeUp implements the api.Resurrector interface
func (wb *Amperfied) WakeUp() error {
	// locking aborts an ongoing phase switch and the charger falls back to the previous phases
	if wb.phaseSwitchInProgress() {
		wb.log.DEBUG.Println("wake-up: skipped during phase switch")
		return nil
	}

	// force status F by locking
	if err := wb.set(ampRegRemoteLock, 0); err == nil {
		// Takes at least ~10 sec to return to normal operation
		// after locking even if unlocking immediately.
		wb.wakeup = true
	}

	// return to normal operation by unlocking after ~10 sec
	return wb.set(ampRegRemoteLock, 1)
}

// phases1p3p implements the api.PhaseSwitcher interface
func (wb *Amperfied) phases1p3p(phases int) error {
	accepted, _, err := wb.phaseSwitchAccepted()
	if err != nil {
		return err
	}

	// the charger discards switch commands while disabled, keep it for the next enable
	if !accepted {
		wb.log.DEBUG.Printf("phase switch to %dp deferred until charger is enabled", phases)
	} else if err := wb.switchPhases(phases); err != nil {
		return err
	}

	wb.phases = phases
	wb.switchPending = true
	wb.switchAttempts = 0
	if accepted {
		wb.switchAttempts = 1
	}

	return nil
}

// switchPhases commands the phase switch
func (wb *Amperfied) switchPhases(phases int) error {
	b, err := wb.conn.ReadHoldingRegisters(ampRegPhaseSwitchDuration, 1)
	if err != nil {
		return fmt.Errorf("phase-switch duration: %w", err)
	}

	if err := wb.set(ampRegPhaseSwitchControl, uint16(phases)); err != nil {
		return err
	}

	wb.switchStart = time.Now()
	wb.switchDuration = time.Duration(binary.BigEndian.Uint16(b)) * time.Second

	return nil
}

// phaseSwitchAccepted returns if the charger accepts a phase switch command, which requires a
// connected vehicle and an enabled charger. It is only executed reliably while charging.
func (wb *Amperfied) phaseSwitchAccepted() (accepted, charging bool, err error) {
	b, err := wb.conn.ReadInputRegisters(ampRegChargingState, 1)
	if err != nil {
		return false, false, err
	}

	// status B or C
	s := binary.BigEndian.Uint16(b)
	if s < 4 || s > 7 {
		return false, false, nil
	}

	if b, err = wb.conn.ReadHoldingRegisters(ampRegAmpsConfig, 1); err != nil {
		return false, false, err
	}

	accepted = binary.BigEndian.Uint16(b) != 0

	return accepted, accepted && s >= 6, nil
}

// applyPendingPhases sends the pending phase switch until the charger confirms the phases
func (wb *Amperfied) applyPendingPhases() error {
	// give the charger time to execute the previous command
	if !wb.switchPending || wb.switchAttempts > 0 && wb.switchCommanded() {
		return nil
	}

	b, err := wb.conn.ReadInputRegisters(ampRegPhaseSwitchState, 1)
	if err != nil {
		return err
	}

	switch int(binary.BigEndian.Uint16(b)) {
	case 0:
		// charger is switching
		return nil
	case wb.phases:
		wb.switchPending = false
		return nil
	}

	// without charging, repeating an ignored command has no effect
	accepted, charging, err := wb.phaseSwitchAccepted()
	if err != nil || !accepted || wb.switchAttempts > 0 && !charging {
		return err
	}

	// give up and report the actual phases
	if wb.switchAttempts >= ampPhaseSwitchAttempts {
		wb.log.DEBUG.Printf("phase switch to %dp not executed after %d attempts", wb.phases, wb.switchAttempts)
		wb.switchPending = false
		return nil
	}

	if err := wb.switchPhases(wb.phases); err != nil {
		return err
	}

	wb.switchAttempts++
	wb.log.DEBUG.Printf("phase switch to %dp sent, attempt %d", wb.phases, wb.switchAttempts)

	return nil
}

// switchCommanded returns true while the charger may not yet have started the commanded switch
func (wb *Amperfied) switchCommanded() bool {
	return !wb.switchStart.IsZero() && time.Since(wb.switchStart) < wb.switchDuration
}

// phaseSwitchInProgress returns true while a phase switch is commanded or executed by the charger
func (wb *Amperfied) phaseSwitchInProgress() bool {
	if wb.switchStart.IsZero() {
		return false
	}

	// charger may start switching well after the command, cover that gap
	if wb.switchCommanded() {
		return true
	}

	// unknown state must not risk aborting a switch
	b, err := wb.conn.ReadInputRegisters(ampRegPhaseSwitchState, 1)
	if err != nil {
		wb.log.DEBUG.Printf("phase-switch state: %v", err)
		return true
	}

	return binary.BigEndian.Uint16(b) == 0
}

// getPhases implements the api.PhaseGetter interface
func (wb *Amperfied) getPhases() (int, error) {
	if err := wb.applyPendingPhases(); err != nil {
		return 0, err
	}

	// charger still reports the previous phases until it executes the switch
	if wb.switchPending {
		return wb.phases, nil
	}

	b, err := wb.conn.ReadInputRegisters(ampRegPhaseSwitchState, 1)
	if err != nil {
		return 0, err
	}

	phases := int(binary.BigEndian.Uint16(b))
	if phases == 0 {
		return wb.phases, nil
	}

	return phases, nil
}
