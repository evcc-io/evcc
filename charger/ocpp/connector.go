package ocpp

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
)

type Connector struct {
	log   *util.Logger
	mu    sync.Mutex
	clock clock.Clock // mockable time
	cp    *CP
	id    int

	status   *core.StatusNotificationRequest
	statusC  chan struct{}
	rebooted bool
	boots    int

	meterUpdated      time.Time // local receive time, drives watchdog and timeout
	meterTimestamp    time.Time // charger sample time, orders incoming meter values
	energyTimestamp   time.Time // charger time of the total energy register, orders meterStart against samples
	meterStartUpdated time.Time // local receive time of meterStart, keeps the baseline readable after idle
	meterStart        float64   // meter total at transaction start in Wh
	relativeEnergy    bool      // energy register counts per transaction, meterStart is added to report the meter total
	energyTxnId       int       // last transaction that delivered its own live total energy samples
	measurements      map[types.Measurand]types.SampledValue

	txnId        int
	idTag        string
	stoppedTxnId int // some charge points keep reporting the stopped transaction in triggered meter values

	remoteIdTag string

	meterInterval time.Duration

	onStatusChange func()
}

func NewConnector(ctx context.Context, log *util.Logger, id int, cp *CP, idTag string, meterInterval time.Duration) (*Connector, error) {
	conn := &Connector{
		log:          log,
		cp:           cp,
		id:           id,
		clock:        clock.New(),
		statusC:      make(chan struct{}, 1),
		measurements: make(map[types.Measurand]types.SampledValue),

		remoteIdTag:   idTag,
		meterInterval: meterInterval,
	}

	if err := cp.registerConnector(id, conn); err != nil {
		return nil, err
	}

	go func() {
		// deregister connector when the context is cancelled
		<-ctx.Done()
		cp.deregisterConnector(conn.id)
	}()

	// trigger status for all connectors

	var ok bool
	// apply cached status if available
	cp.cs.WithConnectorStatus(cp.ID(), id, func(status *core.StatusNotificationRequest) {
		if _, err := cp.OnStatusNotification(status); err == nil {
			ok = true
		}
	})

	// only trigger if we don't already have a status
	if !ok && cp.HasRemoteTriggerFeature {
		if err := cp.TriggerMessageRequest(0, core.StatusNotificationFeatureName); err != nil {
			cp.log.WARN.Printf("failed triggering StatusNotification: %v", err)
		}
	}

	return conn, nil
}

func (conn *Connector) TestClock(clock clock.Clock) {
	conn.mu.Lock()
	defer conn.mu.Unlock()
	conn.clock = clock
}

// OnStatusChange registers a callback for status changes relevant to the loadpoint
func (conn *Connector) OnStatusChange(f func()) {
	conn.mu.Lock()
	defer conn.mu.Unlock()
	conn.onStatusChange = f
}

func (conn *Connector) ID() int {
	return conn.id
}

func (conn *Connector) IdTag() string {
	conn.mu.Lock()
	defer conn.mu.Unlock()
	return conn.idTag
}

// getScheduleLimit queries the current or power limit the charge point is currently set to offer
func (conn *Connector) GetScheduleLimit(duration int) (float64, error) {
	schedule, err := conn.cp.GetCompositeScheduleRequest(conn.id, duration)
	if err != nil {
		return 0, err
	}

	// return first (current) period limit
	if schedule != nil && schedule.ChargingSchedule != nil && len(schedule.ChargingSchedule.ChargingSchedulePeriod) > 0 {
		return schedule.ChargingSchedule.ChargingSchedulePeriod[0].Limit, nil
	}

	return 0, fmt.Errorf("invalid ChargingSchedule")
}

// WatchDog triggers meter values messages if older than timeout.
// Must be wrapped in a goroutine.
func (conn *Connector) WatchDog(ctx context.Context, timeout time.Duration) {
	for tick := time.NewTicker(2 * time.Second); ; {
		conn.mu.Lock()
		update := conn.clock.Since(conn.meterUpdated) > timeout
		conn.mu.Unlock()

		if update {
			conn.TriggerMessageRequest(core.MeterValuesFeatureName)
		}

		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Initialized waits for initial charge point status notification
func (conn *Connector) Initialized() error {
	trigger := time.After(Timeout / 2)
	timeout := time.After(Timeout)
	for {
		select {
		case <-conn.statusC:
			return nil

		case <-trigger: // try to trigger StatusNotification again as last resort even when the charger does not report RemoteTrigger support
			conn.TriggerMessageRequest(core.StatusNotificationFeatureName)

		case <-timeout:
			return api.ErrTimeout
		}
	}
}

// TransactionID returns the current transaction id
func (conn *Connector) TransactionID() (int, error) {
	if !conn.cp.Connected() {
		return 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	return conn.txnId, nil
}

// Status returns the unmapped charge point status
func (conn *Connector) Status() (core.ChargePointStatus, error) {
	if !conn.cp.Connected() {
		return "", api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	if conn.status == nil {
		return core.ChargePointStatusUnavailable, nil
	}

	// per OCPP 1.6 an error code is a warning unless the status is Faulted
	if conn.status.Status != core.ChargePointStatusFaulted {
		return conn.status.Status, nil
	}

	// some chargers report Faulted for errors they keep charging through, e.g. ABL eMH2
	if conn.txnId != 0 {
		if power, err := conn.currentPower(); err == nil && power > 0 {
			return core.ChargePointStatusCharging, nil
		}
		return core.ChargePointStatusSuspendedEV, nil
	}

	return "", fmt.Errorf("%s: %s", conn.status.ErrorCode, conn.status.Info)
}

// Faulted returns true if the connector reports Faulted, its status then follows the transaction
func (conn *Connector) Faulted() bool {
	conn.mu.Lock()
	defer conn.mu.Unlock()

	return conn.status != nil && conn.status.Status == core.ChargePointStatusFaulted
}

// BootCount returns the number of BootNotifications received since the connector was created.
func (conn *Connector) BootCount() int {
	conn.mu.Lock()
	defer conn.mu.Unlock()

	return conn.boots
}

// Idle reports a connector that is Available or Preparing without transaction.
// Idle chargers may offer their hardware maximum or a placeholder regardless of the profile.
func (conn *Connector) Idle() bool {
	conn.mu.Lock()
	defer conn.mu.Unlock()

	return conn.status != nil && conn.txnId == 0 &&
		(conn.status.Status == core.ChargePointStatusAvailable || conn.status.Status == core.ChargePointStatusPreparing)
}

// NeedsAuthentication checks if local authentication or an initial RemoteStartTransaction is required
func (conn *Connector) NeedsAuthentication() bool {
	if !conn.cp.Connected() {
		return false
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	return conn.isWaitingForAuth()
}

// isWaitingForAuth checks if meter values are outdated.
// Must only be called while holding lock.
func (conn *Connector) isWaitingForAuth() bool {
	return conn.status != nil && conn.txnId == 0 && conn.status.Status == core.ChargePointStatusPreparing
}

// isMeterTimeout checks if meter values are outdated.
// Must only be called while holding lock.
func (conn *Connector) isMeterTimeout() bool {
	return conn.isStale(conn.meterUpdated)
}

// isStale checks if a local receive time is older than the meter timeout.
// Must only be called while holding lock.
func (conn *Connector) isStale(t time.Time) bool {
	return conn.clock.Since(t) > max(conn.meterInterval+10*time.Second, Timeout)
}

var _ api.CurrentGetter = (*Connector)(nil)

// GetMaxCurrent returns the maximum phase current the charge point is set to offer
func (conn *Connector) GetMaxCurrent() (float64, error) {
	if !conn.cp.Connected() {
		return 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	// fallthrough for last value on timeout when no transaction is running
	if conn.isMeterTimeout() {
		return 0, api.ErrTimeout
	}

	if m, ok := conn.measurements[types.MeasurandCurrentOffered]; ok {
		f, err := strconv.ParseFloat(m.Value, 64)
		return scale(f, m.Unit), err
	}

	return 0, api.ErrNotAvailable
}

// GetMaxPower returns the maximum power the charge point is set to offer
func (conn *Connector) GetMaxPower() (float64, error) {
	if !conn.cp.Connected() {
		return 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	// fallthrough for last value on timeout when no transaction is running
	if conn.txnId != 0 && conn.isMeterTimeout() {
		return 0, api.ErrTimeout
	}

	if m, ok := conn.measurements[types.MeasurandPowerOffered]; ok {
		f, err := strconv.ParseFloat(m.Value, 64)
		return scale(f, m.Unit), err
	}

	return 0, api.ErrNotAvailable
}

func (conn *Connector) phaseMeasurements(measurement, suffix types.Measurand) ([3]float64, bool, error) {
	var (
		res   [3]float64
		found bool
	)

	for i := range res {
		key := getPhaseKey(measurement, i+1) + suffix

		m, ok := conn.measurements[key]
		if !ok {
			continue
		}
		found = true

		f, err := strconv.ParseFloat(m.Value, 64)
		if err != nil {
			return res, found, fmt.Errorf("invalid phase value %s: %w", key, err)
		}

		res[i] = scale(f, m.Unit)
	}

	return res, found, nil
}

var _ api.Meter = (*Connector)(nil)

func (conn *Connector) CurrentPower() (float64, error) {
	if !conn.cp.Connected() {
		return 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	return conn.currentPower()
}

// currentPower returns the measured power.
// Must only be called while holding lock.
func (conn *Connector) currentPower() (float64, error) {
	// zero value on timeout when no transaction is running
	if conn.isMeterTimeout() {
		if conn.txnId != 0 {
			return 0, api.ErrTimeout
		}

		return 0, nil
	}

	if m, ok := conn.measurements[types.MeasurandPowerActiveImport]; ok {
		f, err := strconv.ParseFloat(m.Value, 64)
		return scale(f, m.Unit), err
	}

	// fallback for missing total power
	for _, suffix := range []types.Measurand{"", "-N"} {
		if res, found, err := conn.phaseMeasurements(types.MeasurandPowerActiveImport, suffix); found {
			return res[0] + res[1] + res[2], err
		}
	}

	// no power measurand: chargers that only report energy while idle (e.g. Mennekes ACU)
	// never send power outside a transaction, so report zero as nothing is charging
	if conn.txnId == 0 {
		return 0, nil
	}

	return 0, api.ErrNotAvailable
}

func (conn *Connector) TotalEnergy() (float64, error) {
	if !conn.cp.Connected() {
		return 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	// fallthrough for last value on timeout when no transaction is running
	if conn.txnId != 0 && conn.isMeterTimeout() && conn.isStale(conn.meterStartUpdated) {
		return 0, api.ErrTimeout
	}

	if m, ok := conn.measurements[types.MeasurandEnergyActiveImportRegister]; ok {
		f, err := strconv.ParseFloat(m.Value, 64)
		return scale(f, m.Unit) / 1e3, err
	}

	// session-relative registers count from meterStart
	var offset float64
	if conn.relativeEnergy {
		offset = conn.meterStart
	}

	// fallback for missing total energy
	for _, suffix := range []types.Measurand{"", "-N"} {
		if res, found, err := conn.phaseMeasurements(types.MeasurandEnergyActiveImportRegister, suffix); found {
			return (offset + res[0] + res[1] + res[2]) / 1e3, err
		}
	}

	if conn.relativeEnergy {
		return offset / 1e3, nil
	}

	return 0, api.ErrNotAvailable
}

func (conn *Connector) Soc() (float64, error) {
	if !conn.cp.Connected() {
		return 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	// fallthrough for last value on timeout when no transaction is running
	if conn.txnId != 0 && conn.isMeterTimeout() {
		return 0, api.ErrTimeout
	}

	if m, ok := conn.measurements[types.MeasurandSoC]; ok {
		return strconv.ParseFloat(m.Value, 64)
	}

	return 0, api.ErrNotAvailable
}

func scale(f float64, scale types.UnitOfMeasure) float64 {
	switch {
	case strings.HasPrefix(string(scale), "k"):
		return f * 1e3
	case strings.HasPrefix(string(scale), "m"):
		return f / 1e3
	default:
		return f
	}
}

func getPhaseKey(key types.Measurand, phase int) types.Measurand {
	return key + types.Measurand(".L"+strconv.Itoa(phase))
}

func (conn *Connector) Currents() (float64, float64, float64, error) {
	if !conn.cp.Connected() {
		return 0, 0, 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	// zero value on timeout when no transaction is running
	if conn.isMeterTimeout() {
		if conn.txnId != 0 {
			return 0, 0, 0, api.ErrTimeout
		}

		return 0, 0, 0, nil
	}

	for _, suffix := range []types.Measurand{"", "-N"} {
		if res, found, err := conn.phaseMeasurements(types.MeasurandCurrentImport, suffix); found {
			return res[0], res[1], res[2], err
		}
	}

	return 0, 0, 0, api.ErrNotAvailable
}

func (conn *Connector) Voltages() (float64, float64, float64, error) {
	if !conn.cp.Connected() {
		return 0, 0, 0, api.ErrTimeout
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	// fallthrough for last value on timeout when no transaction is running
	if conn.txnId != 0 && conn.isMeterTimeout() {
		return 0, 0, 0, api.ErrTimeout
	}

	for _, suffix := range []types.Measurand{"-N", ""} {
		if res, found, err := conn.phaseMeasurements(types.MeasurandVoltage, suffix); found {
			return res[0], res[1], res[2], err
		}
	}

	return 0, 0, 0, api.ErrNotAvailable
}
