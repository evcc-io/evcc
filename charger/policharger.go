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
	"sync"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
)

// Policharger charger implementation for the Ulartec Policharger 8.1 series.
// Charging is switched by the charge lock in "normally locked" mode. A session only
// starts about 200 s after the setpoint reached the start threshold, so the setpoint
// is kept at or above it between sessions and lowered once charging has started.
type Policharger struct {
	log      *util.Logger
	conn     *modbus.Connection
	mu       sync.Mutex // Status may run concurrently with the control loop
	current  uint16
	setpoint uint16
	locked   bool // charging may continue for seconds after locking
}

const (
	polRegModel        = 1
	polRegConnector    = 2
	polRegSoftware     = 3 // major, minor
	polRegThreePhase   = 25
	polRegPVManagement = 28
	polRegLockType     = 30
	polRegCurrent      = 37
	polRegCharging     = 41
	polRegReference    = 43
	polRegManualLimit  = 44
	polRegTotalEnergy  = 76 // uint32 low word first, 0.01 Wh
	polRegSetpoint     = 80
	polRegConnectedPin = 86 // valid in normally locked mode only
	polRegChargeLock   = 88

	polLockTypeNormallyLocked = 1
	polStartCurrent           = 14
)

func init() {
	registry.AddCtx("policharger", NewPolichargerFromConfig)
}

// NewPolichargerFromConfig creates a Policharger charger from generic config
func NewPolichargerFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := modbus.Settings{
		ID: 1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewPolicharger(ctx, cc)
}

// NewPolicharger creates a Policharger charger
func NewPolicharger(ctx context.Context, settings modbus.Settings) (api.Charger, error) {
	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.LoggerFromContext(ctx, "policharger")
	conn.Logger(log)

	wb := &Policharger{
		log:     log,
		conn:    conn,
		current: 6,
	}

	// in normal mode the raised setpoint would start charging without evcc
	if v, err := wb.get(polRegLockType); err != nil {
		return nil, fmt.Errorf("lock type: %w", err)
	} else if v != polLockTypeNormallyLocked {
		return nil, errors.New(`lock type ("Tipo de bloqueo") must be set to "1 Bloqueado" in the charger menu`)
	}

	// the internal PV management would regulate the setpoint alongside evcc
	if v, err := wb.get(polRegPVManagement); err != nil {
		log.WARN.Printf("internal PV management: %v", err)
	} else if v != 0 {
		log.WARN.Println("internal PV management is enabled, disable it in the charger menu")
	}

	if wb.setpoint, err = wb.get(polRegSetpoint); err != nil {
		return nil, fmt.Errorf("setpoint: %w", err)
	}

	charging, err := wb.get(polRegCharging)
	if err != nil {
		return nil, fmt.Errorf("charging: %w", err)
	}

	if charging != 0 {
		// keep a running session at its current until evcc requests another one
		if wb.setpoint >= 6 && wb.setpoint <= 32 {
			wb.current = wb.setpoint
		}
	} else if err := wb.Enable(false); err != nil {
		// an unlocked idle charger would start once the setpoint is raised
		return nil, fmt.Errorf("charge lock: %w", err)
	}

	return wb, nil
}

func (wb *Policharger) get(reg uint16) (uint16, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 1)
	if err != nil {
		return 0, fmt.Errorf("read register %d: %w", reg, err)
	}
	return binary.BigEndian.Uint16(b), nil
}

func (wb *Policharger) set(reg, val uint16) error {
	if _, err := wb.conn.WriteSingleRegister(reg, val); err != nil {
		return fmt.Errorf("write register %d: %w", reg, err)
	}
	return nil
}

// getEnergy reads a 32-bit energy counter in a single request and returns kWh
func (wb *Policharger) getEnergy(reg uint16) (float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 2)
	if err != nil {
		return 0, fmt.Errorf("read register %d: %w", reg, err)
	}
	return float64(uint32(binary.BigEndian.Uint16(b[2:]))<<16|uint32(binary.BigEndian.Uint16(b))) / 1e5, nil
}

// updateSetpoint keeps the setpoint at or above the start threshold while idle or locked
// and applies the requested current while charging. Raising it from below the threshold
// while stopped restarts the start delay.
func (wb *Policharger) updateSetpoint(charging bool, current uint16) error {
	setpoint := max(current, polStartCurrent)
	if charging && !wb.locked {
		setpoint = current
	} else if v, err := wb.get(polRegSetpoint); err == nil {
		// the setpoint is volatile and lost when the charger restarts
		wb.setpoint = v
	} else {
		wb.setpoint = 0
	}

	if setpoint == wb.setpoint {
		return nil
	}

	if err := wb.set(polRegSetpoint, setpoint); err != nil {
		// the write may have been applied despite the error, force a rewrite
		wb.setpoint = 0
		return err
	}

	wb.setpoint = setpoint
	return nil
}

// Status implements the api.Charger interface
func (wb *Policharger) Status() (api.ChargeStatus, error) {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	charging, err := wb.get(polRegCharging)
	if err != nil {
		return api.StatusNone, err
	}

	// keep reporting status so the loadpoint can still stop charging
	if err := wb.updateSetpoint(charging != 0, wb.current); err != nil {
		wb.log.WARN.Printf("setpoint: %v", err)
	}

	if charging != 0 {
		return api.StatusC, nil
	}

	connected, err := wb.get(polRegConnectedPin)
	if err != nil {
		return api.StatusNone, err
	}

	if connected != 0 {
		return api.StatusB, nil
	}

	return api.StatusA, nil
}

// Enabled implements the api.Charger interface
func (wb *Policharger) Enabled() (bool, error) {
	v, err := wb.get(polRegChargeLock)
	return v == 0, err
}

// Enable implements the api.Charger interface
func (wb *Policharger) Enable(enable bool) error {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	if enable {
		if err := wb.set(polRegChargeLock, 0); err != nil {
			return err
		}
		wb.locked = false
		return nil
	}

	wb.locked = true

	// raising the setpoint to the threshold only after the stop would restart the start delay
	if err := wb.updateSetpoint(false, wb.current); err != nil {
		wb.log.WARN.Printf("setpoint: %v", err)
	}

	return wb.set(polRegChargeLock, 1)
}

// MaxCurrent implements the api.Charger interface
func (wb *Policharger) MaxCurrent(current int64) error {
	if current < 6 || current > 32 {
		return fmt.Errorf("invalid current %d", current)
	}

	wb.mu.Lock()
	defer wb.mu.Unlock()

	charging, err := wb.get(polRegCharging)
	if err != nil {
		return err
	}

	if err := wb.updateSetpoint(charging != 0, uint16(current)); err != nil {
		return err
	}

	wb.current = uint16(current)
	return nil
}

var _ api.MeterEnergy = (*Policharger)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (wb *Policharger) TotalEnergy() (float64, error) {
	return wb.getEnergy(polRegTotalEnergy)
}

var _ api.Diagnosis = (*Policharger)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *Policharger) Diagnose() {
	for _, reg := range []struct {
		addr uint16
		name string
	}{
		{polRegModel, "Model"},
		{polRegConnector, "Connector type"},
		{polRegThreePhase, "Three-phase"},
		{polRegPVManagement, "PV management"},
		{polRegLockType, "Lock type"},
		{polRegCurrent, "Charging current"},
		{polRegCharging, "Charging"},
		{polRegReference, "Offered current"},
		{polRegManualLimit, "Manual charging current limit"},
		{polRegSetpoint, "Current setpoint"},
		{polRegConnectedPin, "Connected pin 1"},
		{polRegChargeLock, "Charge lock 1"},
	} {
		if v, err := wb.get(reg.addr); err == nil {
			fmt.Printf("\t%d %s:\t%d\n", reg.addr, reg.name, v)
		}
	}

	if b, err := wb.conn.ReadHoldingRegisters(polRegSoftware, 2); err == nil {
		fmt.Printf("\t%d Software version:\t%d.%02d\n", polRegSoftware, binary.BigEndian.Uint16(b), binary.BigEndian.Uint16(b[2:]))
	}
}
