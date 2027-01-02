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

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
)

// PrachtAlpha charger implementation
type PrachtAlpha struct {
	conn      *modbus.Connection
	connector uint16
	curr      uint16
	control   bool // per-connector release and lock, module software version 2+
}

const (
	prachtTotalCurrent = 40003 - 40001 //   2 total limit of all connectors
	prachtConnCurrent  = 40004 - 40001 //   3 (+1 for second connector)
	prachtRfidCount    = 30075 - 30001 //  74
	prachtModuleVer    = 30101 - 30001 // 100 RFID and Modbus module
	prachtMainboardVer = 30102 - 30001 // 101
	prachtConnControl  = 40103 - 40001 // 102 release/lock, module version 2+
	prachtEnclTemp     = 30104 - 30001 // 103
	prachtConnStatus   = 30107 - 30001 // 106 (+1 for second connector)
	prachtSupplyCurr   = 30115 - 30001 // 114 supply current setting

	prachtControlRelease = 1 // + 10 * connector
	prachtControlLock    = 2 // + 10 * connector
	prachtTotalDefault   = 255
)

func init() {
	registry.AddCtx("pracht-alpha", NewPrachtAlphaFromConfig)
}

// NewPrachtAlphaFromConfig creates a PrachtAlpha charger from generic config
func NewPrachtAlphaFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := struct {
		Connector       uint16
		modbus.Settings `mapstructure:",squash"`
	}{
		Connector: 1,
		Settings: modbus.Settings{
			ID: 1,
		},
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewPrachtAlpha(ctx, cc.Settings, cc.Connector)
}

// NewPrachtAlpha creates PrachtAlpha charger
func NewPrachtAlpha(ctx context.Context, settings modbus.Settings, connector uint16) (api.Charger, error) {
	conn, err := settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	log := util.LoggerFromContext(ctx, "pracht")
	conn.Logger(log)

	// values other than 1 and 2 are accepted for compatibility
	if connector > 1 {
		connector = 2
	} else {
		connector = 1
	}

	wb := &PrachtAlpha{
		conn:      conn,
		connector: connector,
		curr:      6,
	}

	b, err := wb.conn.ReadHoldingRegisters(prachtModuleVer, 1)
	if err != nil {
		return nil, fmt.Errorf("module version: %w", err)
	}

	// module version 1 cannot stop a connector by its setpoint alone (https://github.com/evcc-io/evcc/issues/3738)
	wb.control = binary.BigEndian.Uint16(b) >= 2
	if !wb.control {
		return wb, nil
	}

	// total limit of all connectors is an installation setting, earlier versions wrote connector setpoints to it
	if b, err = wb.conn.ReadHoldingRegisters(prachtTotalCurrent, 1); err != nil {
		return nil, fmt.Errorf("total current limit: %w", err)
	}

	if total := binary.BigEndian.Uint16(b); total == 0 {
		if _, err := wb.conn.WriteSingleRegister(prachtTotalCurrent, prachtTotalDefault); err != nil {
			return nil, fmt.Errorf("total current limit: %w", err)
		}
	} else if b, err := wb.conn.ReadHoldingRegisters(prachtSupplyCurr, 1); err == nil {
		if supply := binary.BigEndian.Uint16(b); supply < prachtTotalDefault && total < supply {
			log.WARN.Printf("total current limit %dA is below supply current %dA, check \"Wallbox gesamt\" in the PNI web UI", total, supply)
		}
	}

	return wb, nil
}

func (wb *PrachtAlpha) register(reg int) uint16 {
	return uint16(reg) + wb.connector - 1
}

// Status implements the api.Charger interface
func (wb *PrachtAlpha) Status() (api.ChargeStatus, error) {
	reg := wb.register(prachtConnStatus)
	b, err := wb.conn.ReadHoldingRegisters(reg, 1)
	if err != nil {
		return api.StatusNone, err
	}

	switch u := binary.BigEndian.Uint16(b); u {
	case 0:
		return api.StatusA, nil
	case 1:
		return api.StatusB, nil
	case 2, 3:
		return api.StatusC, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", u)
	}
}

// Enabled implements the api.Charger interface
func (wb *PrachtAlpha) Enabled() (bool, error) {
	reg := wb.register(prachtConnCurrent)

	b, err := wb.conn.ReadHoldingRegisters(reg, 1)
	if err != nil {
		return false, err
	}

	if wb.control || binary.BigEndian.Uint16(b) == 0 {
		return binary.BigEndian.Uint16(b) > 0, nil
	}

	t, err := wb.conn.ReadHoldingRegisters(prachtTotalCurrent, 1)
	if err != nil {
		return false, err
	}

	return binary.BigEndian.Uint16(t) > 0, nil
}

// Enable implements the api.Charger interface
func (wb *PrachtAlpha) Enable(enable bool) error {
	var curr uint16
	if enable {
		curr = wb.curr
	}

	if err := wb.setCurrent(curr); err != nil || !wb.control {
		return err
	}

	cmd := uint16(prachtControlLock)
	if enable {
		cmd = prachtControlRelease
	}

	// register resets to 255 after processing, state is not readable
	_, err := wb.conn.WriteSingleRegister(prachtConnControl, 10*wb.connector+cmd)
	return err
}

func (wb *PrachtAlpha) setCurrent(current uint16) error {
	_, err := wb.conn.WriteSingleRegister(wb.register(prachtConnCurrent), current)

	if err == nil && !wb.control {
		_, err = wb.conn.WriteSingleRegister(prachtTotalCurrent, current)
	}

	return err
}

// MaxCurrent implements the api.Charger interface
func (wb *PrachtAlpha) MaxCurrent(current int64) error {
	err := wb.setCurrent(uint16(current))
	if err == nil {
		wb.curr = uint16(current)
	}
	return err
}

var _ api.Diagnosis = (*PrachtAlpha)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *PrachtAlpha) Diagnose() {
	if b, err := wb.conn.ReadHoldingRegisters(prachtTotalCurrent, 1); err == nil {
		fmt.Printf("\tTotal Current Limit:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(wb.register(prachtConnCurrent), 1); err == nil {
		fmt.Printf("\tConn %d Current Limit:\t%d\n", wb.connector, binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(prachtRfidCount, 1); err == nil {
		fmt.Printf("\tRFID cards learned:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(prachtModuleVer, 1); err == nil {
		fmt.Printf("\tModule Version:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(prachtMainboardVer, 1); err == nil {
		fmt.Printf("\tMainboard Version:\t%d\n", binary.BigEndian.Uint16(b))
	}
	if b, err := wb.conn.ReadHoldingRegisters(prachtEnclTemp, 1); err == nil {
		fmt.Printf("\tEnclosure Temperature:\t%d\n", binary.BigEndian.Uint16(b))
	}
}
