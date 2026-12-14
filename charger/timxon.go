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
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
)

// Timxon charger implementation
type Timxon struct {
	log       *util.Logger
	conn      *modbus.Connection
	base      uint16
	connector int
	current   uint16
	currentMu sync.Mutex
	packed    bool
}

const (
	timxonRegVersion         = 0x0000 // string[16] RO
	timxonRegSerial          = 0x0010 // string[16] RO
	timxonRegNumConnectors   = 0x0020 // Uint16 RO
	timxonRegConnectorState  = 0x0022 // Uint16 RO, one register per connector
	timxonRegCableState      = 0x0024 // Uint16 RO, one register per connector
	timxonRegErrorCode       = 0x0026 // Uint16 RO, one register per connector
	timxonRegCPState         = 0x0028 // Uint16 RO, connector 2 at +1
	timxonRegCPValue         = 0x002A // Uint16 RO, 0.1V, connector 2 at +1
	timxonRegPPState         = 0x002C // Uint16 RO, connector 2 at +1
	timxonRegChargeMode      = 0x002E // Uint16 RW: 1=APP, 2=RFID, 3=Plug & Charge
	timxonRegFallbackCurrent = 0x002F // Uint16 RW, 1A
	timxonRegCommTimeout     = 0x0030 // Uint16 RW
	timxonRegCurrentLimit    = 0x0032 // Uint16 RW, 1A
	timxonRegChargeCommand   = 0x0034 // Uint16 RW: 1=start, 2=stop transaction
	timxonRegIDTagTimeout    = 0x003C // Uint16 RW, 1s

	timxonMinCurrent = 6

	timxonCon1Base = 0x0064
	timxonCon2Base = 0x00C8

	timxonRegConCurrents       = 0  // Uint16 RO 0.1A
	timxonRegConVoltages       = 3  // Uint16 RO 0.1V
	timxonRegConPowers         = 6  // Uint32 RO 1W
	timxonRegConPower          = 12 // Uint32 RO 1W
	timxonRegConEnergy         = 14 // Uint32 RO 0.1kWh
	timxonRegConChargedEnergy  = 16 // Uint16 RO 0.1kWh
	timxonRegConChargeDuration = 17 // Uint32 RO 1s
	timxonRegConMaxCurrent     = 19 // Uint16 RO 0.1A
	timxonRegConMinCurrent     = 20 // Uint16 RO 0.1A
	timxonRegConUID            = 21 // string[16] RO

	// The packed layout is retained only for explicitly configured devices.
	timxonPackedRegConnectorState  = 0x0021
	timxonPackedRegCableState      = 0x0022
	timxonPackedRegErrorCode       = 0x0023
	timxonPackedRegChargeMode      = 0x0025
	timxonPackedRegFallbackCurrent = 0x0026
	timxonPackedRegCommTimeout     = 0x0027
	timxonPackedRegCurrentLimit    = 0x0028
	timxonPackedRegChargeCommand   = 0x0030
	timxonPackedRegConIDTagTimeout = 21
	timxonPackedRegConUID          = 22
)

func init() {
	registry.AddCtx("timxon", NewTimxonFromConfig)
}

// NewTimxonFromConfig creates a TIMXON charger from generic config
func NewTimxonFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := struct {
		modbus.Settings   `mapstructure:",squash"`
		Connector         int
		RegisterMap       string
		TransactionValues bool
	}{
		Settings: modbus.Settings{
			ID: 1,
		},
		Connector:   1,
		RegisterMap: "tmx",
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.TransactionValues {
		return nil, fmt.Errorf("transaction values are unsupported until their reset and pause behavior is verified")
	}

	if cc.RegisterMap != "tmx" && cc.RegisterMap != "packed" {
		return nil, fmt.Errorf("invalid register map %q, must be tmx or packed", cc.RegisterMap)
	}

	charger, err := NewTimxon(ctx, cc.Settings, cc.Connector)
	if err != nil {
		return nil, err
	}
	wb := charger.(*Timxon)
	wb.packed = cc.RegisterMap == "packed"

	return wb, nil
}

// NewTimxon creates a TIMXON charger
func NewTimxon(ctx context.Context, settings modbus.Settings, connector int) (api.Charger, error) {
	if connector < 1 || connector > 2 {
		return nil, fmt.Errorf("invalid connector %d, must be 1 or 2", connector)
	}

	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	log := util.NewLogger("timxon")
	conn.Logger(log.TRACE)

	base := uint16(timxonCon1Base)
	if connector == 2 {
		base = timxonCon2Base
	}

	wb := &Timxon{
		log:       log,
		conn:      conn,
		base:      base,
		connector: connector,
		current:   timxonMinCurrent,
	}

	return wb, nil
}

func (wb *Timxon) connectorReg(reg uint16) uint16 {
	return reg + uint16(wb.connector-1)
}

func (wb *Timxon) readConnectorValue(reg uint16) (uint8, error) {
	value, err := wb.readUint16(reg)
	if err != nil {
		return 0, err
	}

	if wb.connector == 2 {
		value >>= 8
	}

	return uint8(value), nil
}

func (wb *Timxon) readConnectorState() (uint16, error) {
	if !wb.packed {
		return wb.readUint16(wb.connectorReg(timxonRegConnectorState))
	}

	value, err := wb.readConnectorValue(timxonPackedRegConnectorState)
	return uint16(value), err
}

func (wb *Timxon) readCableState() (uint16, error) {
	if !wb.packed {
		return wb.readUint16(wb.connectorReg(timxonRegCableState))
	}

	value, err := wb.readConnectorValue(timxonPackedRegCableState)
	return uint16(value), err
}

func (wb *Timxon) readErrorCode() (uint16, error) {
	reg := uint16(timxonRegErrorCode)
	if wb.packed {
		value, err := wb.readConnectorValue(timxonPackedRegErrorCode)
		return uint16(value), err
	}

	return wb.readUint16(wb.connectorReg(reg))
}

func (wb *Timxon) currentLimitRegister() uint16 {
	reg := uint16(timxonRegCurrentLimit)
	if wb.packed {
		reg = timxonPackedRegCurrentLimit
	}

	return wb.connectorReg(reg)
}

func (wb *Timxon) chargeCommandRegister() uint16 {
	reg := uint16(timxonRegChargeCommand)
	if wb.packed {
		reg = timxonPackedRegChargeCommand
	}

	return wb.connectorReg(reg)
}

func (wb *Timxon) connectorUIDRegister() uint16 {
	offset := uint16(timxonRegConUID)
	if wb.packed {
		offset = timxonPackedRegConUID
	}

	return wb.base + offset
}

func (wb *Timxon) chargeModeRegister() uint16 {
	if wb.packed {
		return timxonPackedRegChargeMode
	}
	return timxonRegChargeMode
}

func (wb *Timxon) readUint16(reg uint16) (uint16, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 1)
	if err != nil {
		return 0, fmt.Errorf("read holding register 0x%04x: %w", reg, err)
	}

	return binary.BigEndian.Uint16(b), nil
}

func (wb *Timxon) readUint32(reg uint16) (uint32, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 2)
	if err != nil {
		return 0, fmt.Errorf("read holding registers 0x%04x-0x%04x: %w", reg, reg+1, err)
	}

	return binary.BigEndian.Uint32(b), nil
}

func (wb *Timxon) writeUint16(reg uint16, value uint16) error {
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, value)

	_, err := wb.conn.WriteMultipleRegisters(reg, 1, b)
	if err != nil {
		return fmt.Errorf("write holding register 0x%04x = %d: %w", reg, value, err)
	}
	return nil
}

func (wb *Timxon) readString(reg, length uint16) (string, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, length)
	if err != nil {
		return "", fmt.Errorf("read string registers 0x%04x-0x%04x: %w", reg, reg+length-1, err)
	}

	value, _, _ := strings.Cut(bytesAsString(b), "\x00")
	return strings.TrimSpace(value), nil
}

// Status implements the api.Charger interface
func (wb *Timxon) Status() (api.ChargeStatus, error) {
	state, err := wb.readConnectorState()
	if err != nil {
		return api.StatusNone, err
	}

	if !wb.packed {
		switch state {
		case 0, 7, 8: // Available, Unavailable, Faulted
			return api.StatusA, nil
		case 1, 3, 4, 5, 6: // Preparing, suspended, finishing, reserved
			return api.StatusB, nil
		case 2: // Charging
			return api.StatusC, nil
		default:
			return api.StatusNone, fmt.Errorf("invalid status: %d", state)
		}
	}

	switch state {
	case
		0, // Wait
		7, // Unavailable
		5: // Fault
		return api.StatusA, nil
	case
		1, // Preparing
		3, // SuspendedEVSE
		4, // Finishing
		6: // Reserved
		return api.StatusB, nil
	case 2: // Charging
		return api.StatusC, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", state)
	}
}

var _ api.StatusReasoner = (*Timxon)(nil)

// StatusReason implements the api.StatusReasoner interface.
func (wb *Timxon) StatusReason() (api.Reason, error) {
	// TIMXON charge mode 2 requires RFID authorization.
	mode, err := wb.readUint16(wb.chargeModeRegister())
	if err != nil {
		return api.ReasonUnknown, err
	}

	if mode != 2 {
		return api.ReasonUnknown, nil
	}

	state, err := wb.readConnectorState()
	if err != nil {
		return api.ReasonUnknown, err
	}

	if state != 1 { // Prepare
		return api.ReasonUnknown, nil
	}

	uid, err := wb.readString(wb.connectorUIDRegister(), 16)
	if err != nil {
		return api.ReasonUnknown, err
	}

	if strings.TrimSpace(uid) == "" {
		mode, err = wb.readUint16(wb.chargeModeRegister())
		if err != nil {
			return api.ReasonUnknown, err
		}
		state, err = wb.readConnectorState()
		if err != nil {
			return api.ReasonUnknown, err
		}
		if mode == 2 && state == 1 {
			return api.ReasonWaitingForAuthorization, nil
		}
	}

	return api.ReasonUnknown, nil
}

// Enabled implements the api.Charger interface
func (wb *Timxon) Enabled() (bool, error) {
	wb.currentMu.Lock()
	defer wb.currentMu.Unlock()

	current, err := wb.readUint16(wb.currentLimitRegister())
	if err != nil {
		return false, err
	}

	if current >= timxonMinCurrent {
		wb.current = current
	}

	return current >= timxonMinCurrent, nil
}

// Enable implements the api.Charger interface
func (wb *Timxon) Enable(enable bool) error {
	wb.currentMu.Lock()
	defer wb.currentMu.Unlock()

	// Charge permission uses the current limit; transaction commands must not be sent here.
	var current uint16
	if enable {
		current = wb.current
	} else {
		actual, err := wb.readUint16(wb.currentLimitRegister())
		if err != nil {
			return err
		}
		if actual >= timxonMinCurrent {
			current = actual
		}
	}

	value := current
	if !enable {
		value = 0
	}
	if err := wb.writeUint16(wb.currentLimitRegister(), value); err != nil {
		return err
	}
	if current >= timxonMinCurrent {
		wb.current = current
	}
	return nil
}

// MaxCurrent implements the api.Charger interface
func (wb *Timxon) MaxCurrent(current int64) error {
	if current < timxonMinCurrent || current > 0xffff {
		return fmt.Errorf("invalid current: %d", current)
	}
	wb.currentMu.Lock()
	defer wb.currentMu.Unlock()

	reg := wb.currentLimitRegister()
	actual, err := wb.readUint16(reg)
	if err != nil {
		return err
	}
	// A positive limit grants permission, so keep it pending while disabled.
	if actual >= timxonMinCurrent {
		if err := wb.writeUint16(reg, uint16(current)); err != nil {
			return err
		}
	}

	wb.current = uint16(current)

	return nil
}

var _ api.CurrentGetter = (*Timxon)(nil)

// GetMaxCurrent implements the api.CurrentGetter interface
func (wb *Timxon) GetMaxCurrent() (float64, error) {
	current, err := wb.readUint16(wb.currentLimitRegister())
	if err != nil {
		return 0, err
	}

	return float64(current), nil
}

var _ api.Meter = (*Timxon)(nil)

// CurrentPower implements the api.Meter interface
func (wb *Timxon) CurrentPower() (float64, error) {
	power, err := wb.readUint32(wb.base + timxonRegConPower)
	if err != nil {
		return 0, err
	}

	return float64(power), nil
}

var _ api.MeterEnergy = (*Timxon)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (wb *Timxon) TotalEnergy() (float64, error) {
	energy, err := wb.readUint32(wb.base + timxonRegConEnergy)
	if err != nil {
		return 0, err
	}

	return float64(energy) / 10, nil
}

// chargedEnergy reads the current or last transaction without assuming when it resets.
func (wb *Timxon) chargedEnergy() (float64, error) {
	energy, err := wb.readUint16(wb.base + timxonRegConChargedEnergy)
	if err != nil {
		return 0, err
	}

	return float64(energy) / 10, nil
}

func (wb *Timxon) readPhaseValues(reg uint16) (float64, float64, float64, error) {
	b, err := wb.conn.ReadHoldingRegisters(reg, 3)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("read phase values from registers 0x%04x-0x%04x: %w", reg, reg+2, err)
	}

	var res [3]float64
	for i := range res {
		res[i] = float64(binary.BigEndian.Uint16(b[2*i:])) / 10
	}

	return res[0], res[1], res[2], nil
}

var _ api.PhaseCurrents = (*Timxon)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *Timxon) Currents() (float64, float64, float64, error) {
	return wb.readPhaseValues(wb.base + timxonRegConCurrents)
}

var _ api.PhaseVoltages = (*Timxon)(nil)

// Voltages implements the api.PhaseVoltages interface
func (wb *Timxon) Voltages() (float64, float64, float64, error) {
	return wb.readPhaseValues(wb.base + timxonRegConVoltages)
}

var _ api.PhasePowers = (*Timxon)(nil)

// Powers implements the api.PhasePowers interface
func (wb *Timxon) Powers() (float64, float64, float64, error) {
	reg := wb.base + timxonRegConPowers
	b, err := wb.conn.ReadHoldingRegisters(reg, 6)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("read phase powers from registers 0x%04x-0x%04x: %w", reg, reg+5, err)
	}

	var res [3]float64
	for i := range res {
		res[i] = float64(binary.BigEndian.Uint32(b[4*i:]))
	}

	return res[0], res[1], res[2], nil
}

// chargeDuration reads the current or last transaction without assuming whether pauses count.
func (wb *Timxon) chargeDuration() (time.Duration, error) {
	duration, err := wb.readUint32(wb.base + timxonRegConChargeDuration)
	if err != nil {
		return 0, err
	}

	return time.Duration(duration) * time.Second, nil
}

var _ api.Identifier = (*Timxon)(nil)

// Identify implements the api.Identifier interface
func (wb *Timxon) Identify() (string, error) {
	return wb.readString(wb.connectorUIDRegister(), 16)
}

var _ api.Diagnosis = (*Timxon)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *Timxon) Diagnose() {
	fmt.Printf("\tConnector:\t%d\n", wb.connector)
	if wb.packed {
		fmt.Println("\tRegister Map:\tpacked connector states (explicit compatibility mode)")
	} else {
		fmt.Println("\tRegister Map:\tTMX_Modbus.xlsx (one register per connector)")
	}
	if u, err := wb.readUint16(timxonRegNumConnectors); err == nil {
		fmt.Printf("\tNumber of connectors:\t%d\n", u)
	}
	if s, err := wb.readString(timxonRegVersion, 16); err == nil {
		fmt.Printf("\tVersion:\t%s\n", s)
	}
	if s, err := wb.readString(timxonRegSerial, 16); err == nil {
		fmt.Printf("\tSerial:\t%s\n", s)
	}
	if u, err := wb.readConnectorState(); err == nil {
		fmt.Printf("\tConnector State:\t%d\n", u)
	}
	if u, err := wb.readCableState(); err == nil {
		fmt.Printf("\tCable State:\t%d\n", u)
	}
	if u, err := wb.readErrorCode(); err == nil {
		fmt.Printf("\tError Code:\t%d\n", u)
	}
	if u, err := wb.readUint16(wb.chargeModeRegister()); err == nil {
		fmt.Printf("\tCharge Mode:\t%d\n", u)
	}
	fallback, timeout := uint16(timxonRegFallbackCurrent), uint16(timxonRegCommTimeout)
	if wb.packed {
		fallback, timeout = timxonPackedRegFallbackCurrent, timxonPackedRegCommTimeout
	}
	if u, err := wb.readUint16(fallback); err == nil {
		fmt.Printf("\tFallback Current:\t%dA\n", u)
	}
	if u, err := wb.readUint16(timeout); err == nil {
		fmt.Printf("\tCommunication Timeout:\t%d\n", u)
	}
	if !wb.packed {
		if u, err := wb.readUint16(wb.connectorReg(timxonRegCPState)); err == nil {
			fmt.Printf("\tCP State:\t%d\n", u)
		}
		if u, err := wb.readUint16(wb.connectorReg(timxonRegCPValue)); err == nil {
			fmt.Printf("\tCP Value:\t%.1fV\n", float64(u)/10)
		}
		if u, err := wb.readUint16(wb.connectorReg(timxonRegPPState)); err == nil {
			fmt.Printf("\tPP State:\t%d\n", u)
		}
	}
	if u, err := wb.readUint16(wb.currentLimitRegister()); err == nil {
		fmt.Printf("\tCurrent Limit:\t%dA\n", u)
	}
	if u, err := wb.readUint16(wb.chargeCommandRegister()); err == nil {
		fmt.Printf("\tCharge Command:\t%d\n", u)
	}
	if u, err := wb.readUint16(wb.base + timxonRegConMaxCurrent); err == nil {
		fmt.Printf("\tDefault Max Current:\t%.1fA\n", float64(u)/10)
	}
	if u, err := wb.readUint16(wb.base + timxonRegConMinCurrent); err == nil {
		fmt.Printf("\tDefault Min Current:\t%.1fA\n", float64(u)/10)
	}
	idtagTimeout := uint16(timxonRegIDTagTimeout)
	if wb.packed {
		idtagTimeout = wb.base + timxonPackedRegConIDTagTimeout
	}
	if u, err := wb.readUint16(idtagTimeout); err == nil {
		fmt.Printf("\tID Tag Timeout:\t%ds\n", u)
	}
	if energy, err := wb.chargedEnergy(); err == nil {
		fmt.Printf("\tTransaction Energy:\t%.1fkWh\n", energy)
	}
	if duration, err := wb.chargeDuration(); err == nil {
		fmt.Printf("\tTransaction Duration:\t%s\n", duration)
	}
	if s, err := wb.readString(wb.connectorUIDRegister(), 16); err == nil {
		fmt.Printf("\tUID:\t%s\n", s)
	}
}
