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
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/sponsor"
	"go.bug.st/serial"
)

// ABLevcc charger implementation for the pre-modbus ABL SURSUM EVCC controller
// https://web.archive.org/web/20160122105853/http://www.abl-sursum.com/global/downloads/bedienungsanleitungen/EVCC.pdf
type ABLevcc struct {
	log     *util.Logger
	mu      sync.Mutex
	uri     string
	device  string
	timeout time.Duration
	conn    ablEvccConn
	r       *bufio.Reader
	addr    uint8
	curr    int // duty cycle in 0.1% steps
	maxA    float64
	enabled bool
}

// ablEvccConn is the transport with net.Conn deadline semantics
type ablEvccConn interface {
	io.ReadWriteCloser
	SetReadDeadline(t time.Time) error
}

// ablEvccSerial adapts a serial port to net.Conn deadline semantics
type ablEvccSerial struct {
	serial.Port
	deadline time.Time
}

func (p *ablEvccSerial) SetReadDeadline(t time.Time) error {
	p.deadline = t
	return nil
}

// Read returns an error on timeout, which the serial port signals as (0, nil)
func (p *ablEvccSerial) Read(b []byte) (int, error) {
	if err := p.Port.SetReadTimeout(max(time.Until(p.deadline), 0)); err != nil {
		return 0, err
	}

	n, err := p.Port.Read(b)
	if n == 0 && err == nil {
		return 0, os.ErrDeadlineExceeded
	}

	return n, err
}

const (
	ablEvccBaudrate = 38400 // fixed line speed, 8N1

	ablEvccCmdFirmware   = 1
	ablEvccCmdStatus     = 2
	ablEvccCmdCpVoltage  = 7
	ablEvccCmdInputs     = 10
	ablEvccCmdGetPwm     = 11
	ablEvccCmdSetPwm     = 12
	ablEvccCmdGetDefault = 26
	ablEvccCmdSetBreak   = 27
	ablEvccCmdClearBreak = 28
	ablEvccCmdGetBreak   = 29
	ablEvccCmdLock       = 30
	ablEvccCmdUnlock     = 31

	ablEvccPwmMin      = 80  // 8.0%, lower end of the signalling range
	ablEvccPwmMax      = 850 // 85.0%, upper end of the linear range (51A)
	ablEvccPwmDisabled = 999 // charging not allowed

	ablEvccMinCurrent = 6

	// CP voltage ADC reading between 9V (EV connected, ~530) and 12V (no EV, ~718)
	ablEvccCpUnplugged = 620
)

var errAblEvccRejected = errors.New("command rejected")

// ablEvccStatus maps the device state machine to the charge status. The status
// is mapped directly since api.ChargeStatusString only evaluates the first
// character and would return both a status and an error for the error states.
var ablEvccStatus = map[int]api.ChargeStatus{
	0:  api.StatusA, // A  Available - waiting for EV
	17: api.StatusA, // A' Unavailable - CP off, EV detection disabled
	3:  api.StatusB, // B1 Undocumented state, might be a transition state, seen in V2.8
	4:  api.StatusB, // B2 SuspendedEV - enabled, waiting for charge request
	9:  api.StatusB, // B' SuspendedEV - charging stopped by EV
	12: api.StatusB, // B1 SuspendedEVSE - halted by bBreakCharge (undocumented)
	13: api.StatusB, // B1 SuspendedEVSE - EV detected
	64: api.StatusB, // B* Undocumented state, seen in V2.8
	5:  api.StatusC, // C  Charging
	6:  api.StatusC, // D  Charging with ventilation
}

func init() {
	registry.AddCtx("abl-evcc", NewABLevccFromConfig)
}

// NewABLevccFromConfig creates an ABL EVCC charger from generic config
func NewABLevccFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := struct {
		URI     string
		Device  string
		Address uint8
		Timeout time.Duration
	}{
		Address: 1,
		Timeout: 2 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewABLevcc(ctx, cc.URI, cc.Device, cc.Address, cc.Timeout)
}

// NewABLevcc creates an ABL EVCC charger
func NewABLevcc(ctx context.Context, uri, device string, addr uint8, timeout time.Duration) (api.Charger, error) {
	if addr < 1 || addr > 8 {
		return nil, fmt.Errorf("invalid address: %d", addr)
	}

	if (uri == "") == (device == "") {
		return nil, errors.New("can only have either uri or device")
	}

	// keep before connecting- the template test instantiates every template
	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	wb := &ABLevcc{
		log:     util.NewLogger("abl-evcc"),
		uri:     uri,
		device:  device,
		timeout: timeout,
		addr:    addr,
		curr:    ablEvccPwm(ablEvccMinCurrent),
	}

	// the available current is limited by the module's default current
	v, err := wb.get(ablEvccCmdGetDefault)
	if err != nil {
		wb.close()
		return nil, fmt.Errorf("default current: %w", err)
	}
	wb.maxA = ablEvccCurrent(v)

	if _, err := wb.Enabled(); err != nil {
		wb.close()
		return nil, err
	}

	go func() {
		<-ctx.Done()
		wb.mu.Lock()
		defer wb.mu.Unlock()
		wb.close()
	}()

	return wb, nil
}

// ablEvccCurrent converts a duty cycle in 0.1% steps into the signalled current (IEC 61851-1)
func ablEvccCurrent(pwm int) float64 {
	return float64(pwm) * 0.06
}

// ablEvccPwm converts a current into a duty cycle in 0.1% steps
func ablEvccPwm(current float64) int {
	current = min(max(current, ablEvccMinCurrent), ablEvccCurrent(ablEvccPwmMax))
	return int(math.Round(current / 0.06))
}

func (wb *ABLevcc) close() {
	if wb.conn != nil {
		_ = wb.conn.Close()
		wb.conn = nil
	}
}

// transact sends a command and returns the reply data. The connection is dropped on
// any error except rejection, so that late replies are never taken for the next answer.
func (wb *ABLevcc) transact(cmd uint8, payload string) (string, error) {
	wb.mu.Lock()
	defer wb.mu.Unlock()

	res, err := wb.exchange(cmd, payload)
	if err != nil && !errors.Is(err, errAblEvccRejected) {
		wb.close()
	}

	return res, err
}

func (wb *ABLevcc) connect() (ablEvccConn, error) {
	if wb.device == "" {
		return net.DialTimeout("tcp", wb.uri, wb.timeout)
	}

	port, err := serial.Open(wb.device, &serial.Mode{
		BaudRate: ablEvccBaudrate,
		DataBits: 8,
		Parity:   serial.NoParity,
		StopBits: serial.OneStopBit,
	})
	if err != nil {
		return nil, err
	}

	return &ablEvccSerial{Port: port}, nil
}

func (wb *ABLevcc) exchange(cmd uint8, payload string) (string, error) {
	if wb.conn == nil {
		conn, err := wb.connect()
		if err != nil {
			return "", err
		}

		wb.conn = conn
		wb.r = bufio.NewReader(conn)
	}

	req := strings.TrimSpace(fmt.Sprintf("!%d %02d %s", wb.addr, cmd, payload)) + "\r\n"
	wb.log.TRACE.Printf("send: %q", req)

	if _, err := wb.conn.Write([]byte(req)); err != nil {
		return "", err
	}

	if err := wb.conn.SetReadDeadline(time.Now().Add(wb.timeout)); err != nil {
		return "", err
	}

	for {
		line, err := wb.r.ReadString('\n')
		if err != nil {
			return "", err
		}

		wb.log.TRACE.Printf("recv: %q", line)

		// skip request echoes and replies of other modules on the bus
		addr, resCmd, data, err := ablEvccParse(line)
		if err != nil || addr != wb.addr || resCmd != cmd {
			continue
		}

		if data == "ERR" {
			return "", fmt.Errorf("%w: %02d", errAblEvccRejected, cmd)
		}

		return data, nil
	}
}

// ablEvccParse splits a device reply of the form ">n cc[ data]". The device pads
// replies with additional spaces, some gateways append a trailing underscore.
func ablEvccParse(line string) (uint8, uint8, string, error) {
	rest, ok := strings.CutPrefix(strings.TrimRight(strings.TrimSpace(line), "_"), ">")
	f := strings.Fields(rest)
	if !ok || len(f) < 2 || len(f) > 3 {
		return 0, 0, "", fmt.Errorf("invalid reply: %q", line)
	}

	addr, err := strconv.ParseUint(f[0], 10, 8)
	if err != nil {
		return 0, 0, "", fmt.Errorf("invalid address: %q", line)
	}

	cmd, err := strconv.ParseUint(f[1], 10, 8)
	if err != nil {
		return 0, 0, "", fmt.Errorf("invalid command: %q", line)
	}

	var data string
	if len(f) == 3 {
		data = f[2]
	}

	return uint8(addr), uint8(cmd), data, nil
}

func (wb *ABLevcc) get(cmd uint8) (int, error) {
	s, err := wb.transact(cmd, "")
	if err != nil {
		return 0, err
	}

	res, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid data: %q", s)
	}

	return res, nil
}

func (wb *ABLevcc) setPwm(pwm int) error {
	_, err := wb.transact(ablEvccCmdSetPwm, fmt.Sprintf("%04d", pwm))
	return err
}

// Status implements the api.Charger interface
func (wb *ABLevcc) Status() (api.ChargeStatus, error) {
	v, err := wb.get(ablEvccCmdStatus)
	if err != nil {
		return api.StatusNone, err
	}
	
	switch v {
	case 33:
		return api.StatusNone, fmt.Errorf("status: %04d, error CS", v)
	case 35:
		return api.StatusNone, fmt.Errorf("status: %04d, error EV", v)
	case 37:
		// Model EVSE553 (cable version): DC sensor fault triggers this error, too.
		return api.StatusNone, fmt.Errorf("status: %04d, error locker or dc fault", v) 
	case 39:
		return api.StatusNone, fmt.Errorf("status: %04d, error ventilation", v)
	case 255:
		return api.StatusNone, fmt.Errorf("status: %04d, state manual", v)
	}

	status, ok := ablEvccStatus[v]
	if !ok {
		return api.StatusNone, fmt.Errorf("invalid status: %04d", v)
	}

	switch {
	case v == 17:
		// A' is only left via RS485, recover from an interrupted CP interruption
		if _, err := wb.transact(ablEvccCmdUnlock, ""); err != nil {
			return api.StatusNone, err
		}

	case v == 12:
		// with bBreakCharge set the state remains B1 after the EV has been unplugged
		cp, err := wb.get(ablEvccCmdCpVoltage)
		if err != nil {
			return api.StatusNone, err
		}

		if cp > ablEvccCpUnplugged {
			return api.StatusA, nil
		}

	case status == api.StatusC:
		// after stopping the module keeps reporting C for minutes until the EV ends the session
		pwm, err := wb.get(ablEvccCmdGetPwm)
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
	v, err := wb.get(ablEvccCmdGetBreak)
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

		if _, err := wb.transact(ablEvccCmdClearBreak, ""); err != nil {
			return err
		}

		wb.enabled = true

		return nil
	}

	// the break flag keeps a newly connected EV waiting, but does not stop an ongoing charge
	if _, err := wb.transact(ablEvccCmdSetBreak, ""); err != nil {
		return err
	}

	wb.enabled = false

	// the module only accepts the stop command while charging (C/D)
	if err := wb.setPwm(ablEvccPwmDisabled); err != nil {
		if errors.Is(err, errAblEvccRejected) {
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
	if !(current >= ablEvccMinCurrent) || math.IsInf(current, 0) {
		return fmt.Errorf("invalid current %.1f", current)
	}

	pwm := ablEvccPwm(min(current, wb.maxA))

	// writing a current while disabled would resume an ongoing charge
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
	v, err := wb.get(ablEvccCmdGetPwm)
	if err != nil {
		return 0, err
	}

	// outside of the signalling range the module does not offer any current
	if v < ablEvccPwmMin || v > ablEvccPwmMax {
		return 0, nil
	}

	return ablEvccCurrent(v), nil
}

var _ api.CurrentLimiter = (*ABLevcc)(nil)

// GetMinMaxCurrent implements the api.CurrentLimiter interface
func (wb *ABLevcc) GetMinMaxCurrent() (float64, float64, error) {
	return ablEvccMinCurrent, wb.maxA, nil
}

var _ api.Diagnosis = (*ABLevcc)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *ABLevcc) Diagnose() {
	if s, err := wb.transact(ablEvccCmdFirmware, ""); err == nil {
		fmt.Printf("\tFirmware: %s\n", s)
	}
	if v, err := wb.get(ablEvccCmdGetDefault); err == nil {
		fmt.Printf("\tMax. current: %.1fA\n", ablEvccCurrent(v))
	}
	if v, err := wb.get(ablEvccCmdInputs); err == nil {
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
	if _, err := wb.transact(ablEvccCmdLock, ""); err != nil {
		return err
	}

	time.Sleep(d)

	_, err := wb.transact(ablEvccCmdUnlock, "")

	return err
}
