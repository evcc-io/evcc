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
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/charger/sma"
	smarest "github.com/evcc-io/evcc/charger/sma-rest"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/hashicorp/go-version"
	"golang.org/x/oauth2"
)

// smaevchager charger implementation
type SmaRest struct {
	implement.Caps
	*request.Helper
	log          *util.Logger
	uri          string // 192.168.XXX.XXX
	cache        time.Duration
	measurementG util.Cacheable[[]smarest.Measurements]
	parameterG   util.Cacheable[[]smarest.Parameters]
	phases       int
	current      float64
	limits       sma.Limits
	switchable   bool // charger selects 1p or 3p by setpoint power
	mu           sync.Mutex
	setpoint     string    // last written WSptMin and WSptMax
	renew        time.Time // next setpoint renewal
	refresh      time.Duration
	enabled      bool
	power        float64
}

// setpoint refresh if the control timeout is unknown
const smaRestRefresh = 30 * time.Second

// setpoint renewal retry after a failed write
const smaRestRetry = 5 * time.Second

func init() {
	// TODO remove deprecated
	registry.AddCtx("sma-rest", NewSmaRestFromConfig)
	registry.AddCtx("smaevcharger", NewSmaRestFromConfig)
}

// NewSmaRestFromConfig creates a SMA EV Charger from generic config
func NewSmaRestFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := struct {
		Uri      string
		User     string
		Password string
		Cache    time.Duration
	}{
		Cache: 5 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.Uri == "" {
		return nil, errors.New("missing uri")
	}

	if cc.User == "" || cc.Password == "" {
		return nil, api.ErrMissingCredentials
	}

	if cc.User == "admin" {
		return nil, errors.New(`user "admin" not allowed, create new user`)
	}

	return NewSmaRest(ctx, cc.Uri, cc.User, cc.Password, cc.Cache)
}

// NewSmaRest creates an SMA EV Charger
func NewSmaRest(ctx context.Context, uri, user, password string, cache time.Duration) (api.Charger, error) {
	log := util.NewLogger("sma-rest").Redact(user, password)

	wb := &SmaRest{
		Caps:    implement.New(),
		Helper:  request.NewHelper(log),
		log:     log,
		cache:   cache,
		phases:  3,
		refresh: smaRestRefresh,
	}

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	// setup cached values
	wb.measurementG = util.ResettableCached(wb._measurementData, wb.cache)
	wb.parameterG = util.ResettableCached(wb._parameterData, wb.cache)

	// newer firmware serves the API via https with a self-signed certificate only, older one via http
	wb.Client.Transport = request.NewTripper(log, transport.Insecure())

	uris := []string{strings.TrimRight(uri, "/")}
	if !strings.Contains(uri, "://") {
		uris = []string{"https://" + uris[0], "http://" + uris[0]}
	}

	var (
		ts  oauth2.TokenSource
		err error
	)
	for _, u := range uris {
		wb.uri = u + "/api/v1"
		if ts, err = smarest.TokenSource(log, wb.uri, user, password); err == nil {
			break
		}
		// an answering server rejects the login, another scheme does not help
		if _, ok := errors.AsType[*request.StatusError](err); ok {
			break
		}
	}
	if err != nil {
		return nil, err
	}

	// replace client transport with authenticated transport
	wb.Client.Transport = &oauth2.Transport{
		Source: ts,
		Base:   wb.Client.Transport,
	}

	// get version
	pkgRev, err := wb.getParameter(sma.NameplatePkgRev)
	if err != nil {
		return nil, err
	}
	swVersion, err := version.NewVersion(strings.TrimSuffix(pkgRev, ".R"))
	if err != nil {
		return nil, err
	}
	refVersion, err := version.NewVersion(smarest.MinAcceptedVersion)
	if err != nil {
		return nil, err
	}

	// check minimum version
	if swVersion.Compare(refVersion) < 0 {
		return nil, fmt.Errorf("charger firmware version not supported - please update >= %s", smarest.MinAcceptedVersion)
	}

	// the parameter list omits the setpoints, the charging mode indicates the write access
	if p, err := wb.parameter(sma.ChrgActChaMod); err != nil || !p.Editable {
		return nil, errors.New("parameters not writable, user requires administrator or installer rights")
	}

	// the setpoint channels are writable even if the parameter list does not contain them, an unknown setpoint counts as enabled so the loadpoint writes its state
	wb.enabled = true
	if enabled, err := wb.setpointEnabled(); err == nil {
		wb.enabled = enabled
	}

	wb.limits = sma.Limits{MinCurrent: 6, Voltage: grid.Voltage}
	if f := wb.positiveParameter(sma.ChrgAMinCha); f > 0 {
		wb.limits.MinCurrent = f
	}
	// phase voltage expected, a line voltage reference is not supported
	if f := wb.positiveParameter(sma.InverterVRef); f > 0 && f < 300 {
		wb.limits.Voltage = f
	}

	wb.switchable = wb.phaseSwitching()
	if !wb.switchable {
		wb.phases = 1
	}
	if wb.switchable {
		implement.Has(wb, implement.PhaseSwitcher(wb.phases1p3p))
		implement.Has(wb, implement.PhaseGetter(wb.getPhases))

		// the charger may already run a 1p setpoint after a restart
		if f, err := wb.readSetpoint(); err == nil && !math.IsNaN(f) && f != 0 {
			wb.power = math.Abs(f)
			wb.phases = wb.limits.Phases(wb.power, wb.phases)
			// phase switching reapplies the current before the loadpoint sets one
			wb.current = wb.power / wb.limits.CurrentToPower(1, wb.phases)
		}
	}

	_, errAccess := wb.getParameter(sma.ChrgChrgLok)
	_, errRelease := wb.getParameter(sma.ChrgChrgApv)
	if errAccess == nil && errRelease == nil {
		implement.Has(wb, implement.StatusReasoner(wb.statusReason))
	}

	// disconnecting after full charge ends the session on the charger side
	if v, err := wb.code(sma.ChrgStpWhenFl); err == nil && v == sma.Yes {
		log.WARN.Println(`"Disconnect after full charge" must be set to "No"`)
	}

	// the charger's own surplus control must not compete with evcc
	if v, err := wb.code(sma.ChrgUseEnergyMeter); err == nil && v == sma.Yes {
		log.WARN.Println(`"Operation with grid connection point meter" should be set to "No"`)
	}

	// with fallback values the charger resumes full power once evcc stops rewriting the setpoint
	if v, err := wb.code(sma.InverterCtlComMssMod); err == nil && v == sma.FallbackValues {
		log.WARN.Println(`"External active power setpoint, fallback behavior" applies fallback values, the charger charges at full power if evcc stops. Consider setting it to stop`)
	}

	// relay switching pauses charging beyond the loadpoint phase switch grace period
	if v, err := wb.code(sma.ChrgMinSwTm); err == nil && (v == sma.SwitchingTime120s || v == sma.SwitchingTime90s) {
		log.WARN.Println(`"Minimum relay switching time" should be at most 60s`)
	}

	// setpoints fall back after the control timeout
	if v, err := wb.getParameter(sma.InverterTmsOutPrc); err == nil {
		if t, err := strconv.ParseFloat(v, 64); err == nil && t > 0 {
			wb.refresh = max(time.Duration(t*float64(time.Second))/2, time.Second)
		}
	}

	// renew an existing setpoint right away, the charger may already run on fallback values and the loadpoint does not rewrite an unchanged state
	if f, err := wb.readSetpoint(); err == nil && !math.IsNaN(f) {
		wb.setpoint = strconv.Itoa(int(math.Round(f)))
		wb.renew = time.Now()
	}

	go wb.watchdog(ctx)

	return wb, nil
}

// watchdog rewrites the setpoint before the charger falls back after the control timeout
func (wb *SmaRest) watchdog(ctx context.Context) {
	for {
		wb.mu.Lock()
		wait := wb.refresh
		if wb.setpoint != "" {
			wait = time.Until(wb.renew)
		}
		wb.mu.Unlock()

		// a failed write moves the deadline forward, check at least at the retry interval
		wait = min(wait, smaRestRetry)

		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}

		wb.mu.Lock()
		if wb.setpoint != "" && !time.Now().Before(wb.renew) {
			next := wb.refresh
			if err := wb.sendSetpoint(wb.setpoint); err != nil {
				wb.log.ERROR.Println("watchdog:", err)
				next = min(next, smaRestRetry)
			}
			wb.renew = time.Now().Add(next)
		}
		wb.mu.Unlock()
	}
}

// setpointPower returns the absolute power of a setpoint value
func (wb *SmaRest) setpointPower(val string) float64 {
	f, _ := strconv.ParseFloat(val, 64)
	return math.Abs(f)
}

// sendSetpoint writes WSptMax and WSptMin to the same value, making the setpoint exact in all charging modes
func (wb *SmaRest) sendSetpoint(val string) error {
	return wb.Send(value(sma.SetpointWSptMax, val), value(sma.SetpointWSptMin, val))
}

// applySetpoint writes the setpoint, zero while disabled
func (wb *SmaRest) applySetpoint() error {
	val := "0"
	if wb.enabled {
		// consumption is negative
		val = strconv.Itoa(-int(math.Round(wb.power)))
	}

	if err := wb.sendSetpoint(val); err != nil {
		// the write may have reached the charger, the watchdog retries the lower of both values
		if prev, err := strconv.Atoi(wb.setpoint); err != nil || math.Abs(float64(prev)) > wb.setpointPower(val) {
			wb.setpoint = val
		}
		wb.renew = time.Now().Add(smaRestRetry)
		return err
	}

	wb.setpoint = val

	wb.renew = time.Now().Add(wb.refresh)

	return nil
}

// Status implements the api.Charger interface
func (wb *SmaRest) Status() (api.ChargeStatus, error) {
	state, err := wb.status()
	if err != nil {
		return api.StatusNone, err
	}

	return sma.ChargeStatus(state)
}

func (wb *SmaRest) status() (sma.Code, error) {
	res, err := wb.getMeasurement(sma.OperationEVehChaStt)
	return sma.Code(res), err
}

// statusReason implements the api.StatusReasoner interface
func (wb *SmaRest) statusReason() (api.Reason, error) {
	access, err := wb.code(sma.ChrgChrgLok)
	if err != nil {
		return api.ReasonUnknown, err
	}

	release, err := wb.code(sma.ChrgChrgApv)
	if err != nil {
		return api.ReasonUnknown, err
	}

	return sma.StatusReason(access, release), nil
}

// Enabled implements the api.Charger interface
func (wb *SmaRest) Enabled() (bool, error) {
	enabled, err := wb.setpointEnabled()

	wb.mu.Lock()
	defer wb.mu.Unlock()

	// keep the cached state in sync, current changes are only written while enabled
	if err == nil {
		wb.enabled = enabled
	}

	return wb.enabled, nil
}

// setpointEnabled reads the setpoint state, the charger is not limited without a setpoint
func (wb *SmaRest) setpointEnabled() (bool, error) {
	f, err := wb.readSetpoint()
	return math.IsNaN(f) || f != 0, err
}

// readSetpoint reads the active setpoint from the live values, the parameter list omits it. NaN means not limited
func (wb *SmaRest) readSetpoint() (float64, error) {
	res, err := wb.measurementG.Get()
	if err != nil {
		return 0, err
	}

	for _, el := range res {
		if el.ChannelId == sma.SetpointWSptMin {
			if len(el.Values) == 0 {
				return math.NaN(), nil
			}
			return float64(el.Values[0].Value), nil
		}
	}

	return 0, &smarest.ErrUnknownMeasurement{Measurement: sma.SetpointWSptMin}
}

// Enable implements the api.Charger interface
func (wb *SmaRest) Enable(enable bool) error {
	// the loadpoint sets the current before enabling, minimum current otherwise
	power := wb.power
	if enable && power == 0 {
		power = wb.calcPower(wb.limits.MinCurrent, wb.phases)
	}

	wb.mu.Lock()
	defer wb.mu.Unlock()

	enabled := wb.enabled
	wb.enabled = enable
	wb.power = power

	if err := wb.applySetpoint(); err != nil {
		wb.enabled = enabled
		return err
	}

	// setpoints do not resume a charger left in stop mode, e.g. by previous evcc versions
	if enable {
		if mode, err := wb.code(sma.ChrgActChaMod); err == nil && mode == sma.ChargeStop {
			return wb.Send(value(sma.ChrgActChaMod, sma.BoostCharging.String()))
		}
	}

	return nil
}

// code reads an enum parameter
func (wb *SmaRest) code(channel string) (sma.Code, error) {
	res, err := wb.getParameter(channel)
	if err != nil {
		return 0, err
	}

	return sma.ParseCode(res)
}

// MaxCurrent implements the api.Charger interface
func (wb *SmaRest) MaxCurrent(current int64) error {
	return wb.MaxCurrentMillis(float64(current))
}

var _ api.ChargerEx = (*SmaRest)(nil)

// maxCurrentMillis implements the api.ChargerEx interface
func (wb *SmaRest) MaxCurrentMillis(current float64) error {
	// lower currents are raised to the minimum current, a rejected value would keep the last setpoint active
	if current <= 0 {
		return fmt.Errorf("invalid current %.5g", current)
	}

	if err := wb.setPower(current, wb.phases); err != nil {
		return err
	}

	wb.current = current

	return nil
}

// setPower writes the setpoint power, the charger selects 1p or 3p internally based on it
func (wb *SmaRest) setPower(current float64, phases int) error {
	power := wb.calcPower(current, phases)

	wb.mu.Lock()
	defer wb.mu.Unlock()

	prev := wb.power
	wb.power = power

	if !wb.enabled {
		return nil
	}

	if err := wb.applySetpoint(); err != nil {
		wb.power = prev
		return err
	}

	return nil
}

// calcPower converts current and phases to the charging power within the charger limits
func (wb *SmaRest) calcPower(current float64, phases int) float64 {
	// the charger derives the phase current from the setpoint and pauses below its minimum current
	power := wb.limits.CurrentToPower(max(current, wb.limits.MinCurrent), phases)

	if wb.switchable {
		power = wb.limits.PhasePower(power, phases)
	}

	// the setpoint is limited by the configured maximum power
	if maxPower := wb.maxPower(); maxPower > 0 {
		power = min(power, maxPower)
	}

	return power
}

// maxPower returns the configured maximum power, 0 if unknown
func (wb *SmaRest) maxPower() float64 {
	p, err := wb.parameter(sma.InverterWMaxIn)
	if err != nil {
		return 0
	}

	v, _ := strconv.ParseFloat(p.Value, 64)
	return math.Abs(v)
}

var _ api.CurrentLimiter = (*SmaRest)(nil)

// GetMinMaxCurrent implements the api.CurrentLimiter interface
func (wb *SmaRest) GetMinMaxCurrent() (float64, float64, error) {
	maxCurrent := wb.positiveParameter(sma.NameplateARtg)
	if maxCurrent == 0 {
		return 0, 0, api.ErrNotAvailable
	}

	return wb.limits.MinCurrent, maxCurrent, nil
}

var _ api.PhasePowerLimiter = (*SmaRest)(nil)

// GetPhaseMinMaxPower implements the api.PhasePowerLimiter interface
func (wb *SmaRest) GetPhaseMinMaxPower(phases int) (float64, float64, error) {
	// the minimum power is not exposed via REST
	lo, hi := wb.limits.PhaseMinMaxPower(phases, wb.switchable, 0, wb.maxPower())
	return lo, hi, nil
}

// phaseSwitching reports whether the charger is able to charge 1p and 3p
func (wb *SmaRest) phaseSwitching() bool {
	maxPower := wb.maxPower()
	if maxPower == 0 {
		wb.log.DEBUG.Println("max power unknown, charging 1p only")
		return false
	}
	if maxPower < wb.limits.PhaseThreshold() {
		wb.log.DEBUG.Printf("max power %.0fW below 3p threshold, charging 1p only", maxPower)
		return false
	}

	// a three phase charger may be installed on a single phase
	if v, err := wb.code(sma.InverterOutPhs); err == nil && (v == sma.PhaseL1 || v == sma.PhaseL2 || v == sma.PhaseL3) {
		wb.log.DEBUG.Println("single phase installation")
		return false
	}

	// single phase devices are rated for the max current on one phase
	maxCurrent := wb.positiveParameter(sma.NameplateARtg)
	if v, err := wb.getParameter(sma.InverterWMaxInRtg); err == nil && maxCurrent > 0 {
		if rated, err := strconv.ParseFloat(v, 64); err == nil && math.Round(math.Abs(rated)/wb.limits.CurrentToPower(maxCurrent, 1)) == 1 {
			wb.log.DEBUG.Println("single phase device")
			return false
		}
	}

	return true
}

// phases1p3p implements the api.PhaseSwitcher interface
func (wb *SmaRest) phases1p3p(phases int) error {
	// loadpoint may not rewrite an unchanged current, hence apply the new phases immediately
	if wb.current > 0 {
		if err := wb.setPower(wb.current, phases); err != nil {
			return err
		}
	}

	wb.phases = phases

	return nil
}

// getPhases implements the api.PhaseGetter interface
func (wb *SmaRest) getPhases() (int, error) {
	power, err := wb.readSetpoint()
	if errors.As(err, new(*smarest.ErrUnknownMeasurement)) {
		return 0, api.ErrNotAvailable
	}
	if err != nil {
		return 0, err
	}

	switch {
	case math.IsNaN(power): // not limited, the charger uses its configured maximum
		power = wb.maxPower()
	case power == 0: // disabled, phases follow the stored setpoint on enable
		wb.mu.Lock()
		power = wb.power
		wb.mu.Unlock()
	}

	if power == 0 {
		return 0, nil
	}

	return wb.limits.Phases(math.Abs(power), wb.phases), nil
}

var _ api.MeterEnergy = (*SmaRest)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (wb *SmaRest) TotalEnergy() (float64, error) {
	res, err := wb.getMeasurement("Measurement.Metering.GridMs.TotWhIn")
	if _, ok := errors.AsType[*smarest.ErrUnknownMeasurement](err); ok {
		res, err = wb.getMeasurement("Measurement.Metering.GridMs.TotWhIn.ChaSta")
	}
	return res / 1e3, err
}

var _ api.Meter = (*SmaRest)(nil)

// CurrentPower implements the api.Meter interface
func (wb *SmaRest) CurrentPower() (float64, error) {
	res, err := wb.getMeasurement("Measurement.Metering.GridMs.TotWIn")
	if _, ok := errors.AsType[*smarest.ErrUnknownMeasurement](err); ok {
		res, err = wb.getMeasurement("Measurement.Metering.GridMs.TotWIn.ChaSta")
	}
	return res, err
}

var _ api.ChargeRater = (*SmaRest)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (wb *SmaRest) ChargedEnergy() (float64, error) {
	res, err := wb.getMeasurement(sma.ChaSessWhIn)
	if _, ok := errors.AsType[*smarest.ErrUnknownMeasurement](err); ok {
		res, err = wb.getMeasurement("Measurement.Metering.GridMs.TotWhIn.ChaSta")
	}
	return res / 1e3, err
}

var _ api.PhaseCurrents = (*SmaRest)(nil)

// Currents implements the api.PhaseCurrents interface
func (wb *SmaRest) Currents() (float64, float64, float64, error) {
	var res [3]float64

	for i, phase := range []string{"A", "B", "C"} {
		val, err := wb.getMeasurement("Measurement.GridMs.A.phs" + phase)
		if err != nil {
			return 0, 0, 0, err
		}

		res[i] = -val
	}

	return res[0], res[1], res[2], nil
}

// reset cache
func (wb *SmaRest) reset() {
	wb.measurementG.Reset()
	wb.parameterG.Reset()
}

func (wb *SmaRest) _measurementData() ([]smarest.Measurements, error) {
	var res []smarest.Measurements
	uri := fmt.Sprintf("%s/measurements/live", wb.uri)
	data := `[{"componentId": "IGULD:SELF"}]`

	req, err := request.New(http.MethodPost, uri, strings.NewReader(data), request.JSONEncoding)
	if err == nil {
		err = wb.DoJSON(req, &res)
	}

	return res, err
}

func (wb *SmaRest) _parameterData() ([]smarest.Parameters, error) {
	var res []smarest.Parameters
	uri := fmt.Sprintf("%s/parameters/search/", wb.uri)
	data := `{"queryItems":[{"componentId":"IGULD:SELF"}]}`

	req, err := request.New(http.MethodPost, uri, strings.NewReader(data), request.JSONEncoding)
	if err == nil {
		err = wb.DoJSON(req, &res)
	}

	return res, err
}

func (wb *SmaRest) getMeasurement(id string) (float64, error) {
	res, err := wb.measurementG.Get()
	if err != nil {
		return 0, err
	}

	for _, el := range res {
		if el.ChannelId == id && len(el.Values) > 0 {
			if v := float64(el.Values[0].Value); !math.IsNaN(v) {
				return v, nil
			}
			return 0, fmt.Errorf("invalid measurement: %s", id)
		}
	}

	return 0, &smarest.ErrUnknownMeasurement{Measurement: id}
}

func (wb *SmaRest) parameter(id string) (smarest.Parameter, error) {
	res, err := wb.parameterG.Get()
	if err != nil {
		return smarest.Parameter{}, err
	}

	if len(res) == 0 {
		return smarest.Parameter{}, fmt.Errorf("unknown parameter: %s", id)
	}

	for _, el := range res[0].Values {
		if el.ChannelId == id {
			return el, nil
		}
	}

	return smarest.Parameter{}, fmt.Errorf("unknown parameter: %s", id)
}

func (wb *SmaRest) getParameter(id string) (string, error) {
	p, err := wb.parameter(id)
	return p.Value, err
}

// positiveParameter returns a numeric parameter, 0 if unavailable or not positive
func (wb *SmaRest) positiveParameter(id string) float64 {
	v, err := wb.getParameter(id)
	if err != nil {
		return 0
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
		return f
	}
	return 0
}

func (wb *SmaRest) Send(values ...smarest.Value) error {
	uri := fmt.Sprintf("%s/parameters/IGULD:SELF/", wb.uri)
	data := smarest.SendParameter{
		Values: values,
	}

	req, err := request.New(http.MethodPut, uri, request.MarshalJSON(data), request.JSONEncoding)
	if err == nil {
		_, err = wb.DoBody(req)
		wb.reset()
	}

	return err
}

// value creates an smarest.Value
func value(id, value string) smarest.Value {
	return smarest.Value{
		Timestamp: time.Now().UTC().Format(smarest.TimestampFormat),
		ChannelId: id,
		Value:     value,
	}
}

var _ api.Diagnosis = (*SmaRest)(nil)

// Diagnose implements the api.Diagnosis interface
func (wb *SmaRest) Diagnose() {
	for _, id := range []string{sma.OperationEVehChaStt, sma.SetpointWSptMax, sma.SetpointWSptMin} {
		if v, err := wb.getMeasurement(id); err == nil {
			fmt.Printf("\t%s:\t%.0f\n", id, v)
		}
	}

	for _, id := range []string{
		sma.NameplateModelStr,
		sma.NameplatePkgRev,
		sma.NameplateARtg,
		sma.ChrgActChaMod,
		sma.ChrgChrgApv,
		sma.ChrgChrgLok,
		sma.ChrgStpWhenFl,
		sma.ChrgUseEnergyMeter,
		sma.ChrgMinSwTm,
		sma.ChrgAMinCha,
		sma.InverterAcALim,
		sma.InverterWMaxIn,
		sma.InverterWMaxInRtg,
		sma.InverterOutPhs,
		sma.InverterVRef,
		sma.InverterWCtlAsymEna,
		sma.InverterVAMaxAsym,
		sma.ChrgAmpCtlAsymEna,
		sma.ChrgAMaxAsym,
		sma.InverterTmsOutPrc,
		sma.InverterCtlComMssMod,
	} {
		p, err := wb.parameter(id)
		if err != nil {
			continue
		}

		fmt.Printf("\t%s:\t%s", id, p.Value)
		if len(p.PossibleValues) > 0 {
			fmt.Printf(" %v", p.PossibleValues)
		}
		if p.Min != nil && p.Max != nil {
			fmt.Printf(" [%g, %g]", *p.Min, *p.Max)
		}
		if !p.Editable {
			fmt.Print(" (read only)")
		}
		fmt.Println()
	}
}
