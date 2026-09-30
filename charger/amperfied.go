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
	"sync"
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
	log  *util.Logger
	conn *modbus.Connection

	mu          sync.Mutex // guards the fields below and all writes to ampRegAmpsConfig
	enabled     bool
	current     uint16
	phases      int
	switchTimer *time.Timer // non-nil while a phase switch is in progress

	wakeup bool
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

	// sync enabled state and current from charger
	if _, err := wb.Enabled(); err != nil {
		return nil, err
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

// inPhaseSwitch returns true while the charger rejects current changes due to an ongoing phase switch.
// Must be called with mu held.
func (wb *Amperfied) inPhaseSwitch() bool {
	return wb.switchTimer != nil
}

// applyAmps writes the desired enabled state and current to the charger.
// Rejected writes during a phase switch are tolerated and re-applied once the switch completes.
// Must be called with mu held.
func (wb *Amperfied) applyAmps() error {
	var cur uint16
	if wb.enabled {
		cur = wb.current
	}

	err := wb.set(ampRegAmpsConfig, cur)
	if err != nil && wb.inPhaseSwitch() {
		wb.log.DEBUG.Printf("amps config during phase switch (will re-apply): %v", err)
		return nil
	}

	return err
}

// Enabled implements the api.Charger interface
func (wb *Amperfied) Enabled() (bool, error) {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	// charger state may lag behind while writes are rejected
	if wb.inPhaseSwitch() {
		return wb.enabled, nil
	}

	b, err := wb.conn.ReadHoldingRegisters(ampRegAmpsConfig, 1)
	if err != nil {
		return false, err
	}

	cur := binary.BigEndian.Uint16(b)

	wb.enabled = cur != 0
	if wb.enabled {
		wb.current = cur
	}

	return wb.enabled, nil
}

// Enable implements the api.Charger interface
func (wb *Amperfied) Enable(enable bool) error {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	prev := wb.enabled
	wb.enabled = enable

	err := wb.applyAmps()
	if err != nil {
		wb.enabled = prev
	}

	return err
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

	wb.mu.Lock()
	defer wb.mu.Unlock()

	prev := wb.current
	wb.current = uint16(10 * current)

	// current is applied on enable
	if !wb.enabled {
		return nil
	}

	err := wb.applyAmps()
	if err != nil {
		wb.current = prev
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
	// phase-switch duration during which no current changes are accepted
	b, err := wb.conn.ReadHoldingRegisters(ampRegPhaseSwitchDuration, 1)
	if err != nil {
		return fmt.Errorf("phase-switch duration: %w", err)
	}
	duration := time.Duration(binary.BigEndian.Uint16(b)) * time.Second

	wb.mu.Lock()
	defer wb.mu.Unlock()

	if err := wb.set(ampRegPhaseSwitchControl, uint16(phases)); err != nil {
		return err
	}

	wb.phases = phases

	// re-apply desired state after phase switch completes to honor interim changes
	if wb.switchTimer != nil {
		wb.switchTimer.Stop()
	}

	var timer *time.Timer
	timer = time.AfterFunc(duration, func() { wb.phaseSwitchCompleted(&timer) })
	wb.switchTimer = timer

	return nil
}

// phaseSwitchCompleted ends the phase switch and re-applies the desired enabled state and current
func (wb *Amperfied) phaseSwitchCompleted(timer **time.Timer) {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	// superseded by a later phase switch
	if wb.switchTimer != *timer {
		return
	}

	wb.switchTimer = nil

	if err := wb.applyAmps(); err != nil {
		wb.log.ERROR.Printf("re-apply amps config after phase switch: %v", err)
	}
}

// getPhases implements the api.PhaseGetter interface
func (wb *Amperfied) getPhases() (int, error) {
	b, err := wb.conn.ReadInputRegisters(ampRegPhaseSwitchState, 1)
	if err != nil {
		return 0, err
	}

	phases := int(binary.BigEndian.Uint16(b))
	if phases == 0 {
		wb.mu.Lock()
		defer wb.mu.Unlock()
		return wb.phases, nil
	}

	return phases, nil
}
