package ocpp

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
	"github.com/stretchr/testify/suite"
)

func TestConnector(t *testing.T) {
	suite.Run(t, new(connTestSuite))
}

type connTestSuite struct {
	suite.Suite
	cp    *CP
	conn  *Connector
	clock *clock.Mock
}

func (suite *connTestSuite) SetupTest() {
	// setup instance
	Instance()
	suite.cp = NewChargePoint(util.NewLogger("foo"), instance, "abc")
	suite.conn, _ = NewConnector(suite.T().Context(), util.NewLogger("foo"), 1, suite.cp, "", Timeout)

	suite.clock = clock.NewMock()
	suite.conn.clock = suite.clock
	suite.conn.cp.connected = true
}

func (suite *connTestSuite) addMeasurements() {
	for _, m := range []types.Measurand{
		types.MeasurandPowerActiveImport,
		types.MeasurandEnergyActiveImportRegister,
		types.MeasurandCurrentImport + ".L1",
		types.MeasurandCurrentImport + ".L2",
		types.MeasurandCurrentImport + ".L3",
		types.MeasurandVoltage + ".L1-N",
		types.MeasurandVoltage + ".L2-N",
		types.MeasurandVoltage + ".L3-N",
		types.MeasurandCurrentOffered,
		types.MeasurandSoC,
	} {
		suite.conn.measurements[m] = types.SampledValue{Value: "1"}
	}
}

func (suite *connTestSuite) TestConnectorNoMeasurements() {
	// connected, no txn, no meter update since 1 hour
	suite.clock.Add(time.Hour)

	// intentionally no error
	res, err := suite.conn.CurrentPower()
	suite.NoError(err, "CurrentPower")
	suite.Equal(res, 0.0, "CurrentPower")

	res1, res2, res3, err := suite.conn.Currents()
	suite.NoError(err, "Currents")
	suite.Equal(res1, 0.0)
	suite.Equal(res2, 0.0)
	suite.Equal(res3, 0.0)

	_, err = suite.conn.GetMaxCurrent()
	suite.Equal(api.ErrTimeout, err, "GetMaxCurrent")

	// api.ErrNotAvailable
	_, err = suite.conn.TotalEnergy()
	suite.Equal(api.ErrNotAvailable, err, "TotalEnergy")
	_, err = suite.conn.Soc()
	suite.Equal(api.ErrNotAvailable, err, "Soc")
	_, _, _, err = suite.conn.Voltages()
	suite.Equal(api.ErrNotAvailable, err, "Voltages")
}

func (suite *connTestSuite) TestConnectorMeasurementsNoTxn() {
	// connected, no txn, no meter update since 1 hour
	suite.addMeasurements()
	suite.clock.Add(time.Hour)

	// intentionally no error
	res, err := suite.conn.CurrentPower()
	suite.NoError(err, "CurrentPower")
	suite.Equal(res, 0.0, "CurrentPower")

	res1, res2, res3, err := suite.conn.Currents()
	suite.NoError(err, "Currents")
	suite.Equal(res1, 0.0)
	suite.Equal(res2, 0.0)
	suite.Equal(res3, 0.0)

	// api.ErrTimeout
	_, err = suite.conn.GetMaxCurrent()
	suite.Equal(api.ErrTimeout, err, "GetMaxCurrent")

	// keep old values
	res, err = suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(res, 0.001, "TotalEnergy")
	res, err = suite.conn.Soc()
	suite.NoError(err, "Soc")
	suite.Equal(res, 1.0, "Soc")
	res1, res2, res3, err = suite.conn.Voltages()
	suite.NoError(err, "Voltages")
	suite.Equal(res1, 1.0, "Voltages")
	suite.Equal(res2, 1.0, "Voltages")
	suite.Equal(res3, 1.0, "Voltages")
}

func (suite *connTestSuite) TestConnectorEnergyOnlyNoTxn() {
	// connected, no txn, only energy register reported (e.g. Mennekes ACU while idle)
	suite.conn.measurements[types.MeasurandEnergyActiveImportRegister] = types.SampledValue{Value: "1000", Unit: types.UnitOfMeasureWh}
	suite.conn.meterUpdated = suite.clock.Now()

	// no power measurand but no running txn: report zero instead of ErrNotAvailable
	res, err := suite.conn.CurrentPower()
	suite.NoError(err, "CurrentPower")
	suite.Equal(0.0, res, "CurrentPower")

	// energy is still reported
	res, err = suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(1.0, res, "TotalEnergy")
}

func (suite *connTestSuite) TestConnectorEnergyOnlyRunningTxn() {
	// connected, running txn, only energy register reported and no power yet
	suite.conn.measurements[types.MeasurandEnergyActiveImportRegister] = types.SampledValue{Value: "1000", Unit: types.UnitOfMeasureWh}
	suite.conn.meterUpdated = suite.clock.Now()
	suite.conn.txnId = 1

	// missing power during an active txn must still surface as not available
	_, err := suite.conn.CurrentPower()
	suite.Equal(api.ErrNotAvailable, err, "CurrentPower")
}

func (suite *connTestSuite) TestConnectorMeasurementsRunningTxnOutdated() {
	// connected, running txn, no meter update since 1 hour
	suite.addMeasurements()
	suite.clock.Add(time.Hour)
	suite.conn.txnId = 1

	_, err := suite.conn.CurrentPower()
	suite.Equal(api.ErrTimeout, err, "CurrentPower")
	_, err = suite.conn.TotalEnergy()
	suite.Equal(api.ErrTimeout, err, "TotalEnergy")
	_, err = suite.conn.GetMaxCurrent()
	suite.Equal(api.ErrTimeout, err, "GetMaxCurrent")
	_, err = suite.conn.Soc()
	suite.Equal(api.ErrTimeout, err, "Soc")
	_, _, _, err = suite.conn.Currents()
	suite.Equal(api.ErrTimeout, err, "Currents")
	_, _, _, err = suite.conn.Voltages()
	suite.Equal(api.ErrTimeout, err, "Voltages")
}

func (suite *connTestSuite) TestConnectorMeasurementsRunningTxn() {
	// connected, running txn, no meter update since 1 hour
	suite.addMeasurements()
	suite.clock.Add(time.Hour)
	suite.conn.meterUpdated = suite.clock.Now()
	suite.conn.txnId = 1

	_, err := suite.conn.CurrentPower()
	suite.NoError(err, "CurrentPower")
	_, err = suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	_, err = suite.conn.GetMaxCurrent()
	suite.NoError(err, "GetMaxCurrent")
	_, err = suite.conn.Soc()
	suite.NoError(err, "Soc")
	_, _, _, err = suite.conn.Currents()
	suite.NoError(err, "Currents")
	_, _, _, err = suite.conn.Voltages()
	suite.NoError(err, "Voltages")
}

// TestOnStatusNotificationClearsStaleTxn ensures that a transaction left over
// from a previous session (e.g. because the charger never sent StopTransaction,
// like the Zaptec Go 2 in local OCPP mode) is cleared when the connector
// returns to Available, so the next Preparing can trigger RemoteStartTransaction.
func (suite *connTestSuite) TestOnStatusNotificationClearsStaleTxn() {
	suite.conn.remoteIdTag = "evcc"
	suite.conn.txnId = 42
	suite.conn.idTag = "stale"

	_, err := suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusAvailable,
		ErrorCode:   core.NoError,
		Timestamp:   types.NewDateTime(suite.clock.Now()),
	})
	suite.NoError(err)
	suite.Equal(0, suite.conn.txnId, "txnId should be cleared on Available")
	suite.Equal("", suite.conn.idTag, "idTag should be cleared on Available")

	// next Preparing notification must now satisfy NeedsAuthentication
	_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusPreparing,
		ErrorCode:   core.NoError,
		Timestamp:   types.NewDateTime(suite.clock.Now().Add(time.Second)),
	})
	suite.NoError(err)
	suite.True(suite.conn.NeedsAuthentication(), "Preparing after Available should require authentication")
}

// TestOnBootNotificationClearsStaleTxn ensures a transaction left over from
// before a reboot is cleared when the connector comes back in Preparing without
// reporting Available first.
func (suite *connTestSuite) TestOnBootNotificationClearsStaleTxn() {
	suite.conn.remoteIdTag = "evcc"
	suite.conn.txnId = 42
	suite.conn.idTag = "stale"

	_, err := suite.cp.OnBootNotification(&core.BootNotificationRequest{})
	suite.NoError(err)
	<-suite.cp.bootNotificationRequestC
	suite.Equal(42, suite.conn.txnId, "txnId should be kept until the next status")

	_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusPreparing,
		ErrorCode:   core.NoError,
	})
	suite.NoError(err)
	suite.Equal(0, suite.conn.txnId, "txnId should be cleared")
	suite.Equal("", suite.conn.idTag, "idTag should be cleared")
	suite.True(suite.conn.NeedsAuthentication(), "Preparing after reboot should require authentication")
}

// TestOnBootNotificationSkipsInconclusiveStatus ensures a status that says
// nothing about the transaction, e.g. Unavailable while booting, does not consume
// the reboot flag.
func (suite *connTestSuite) TestOnBootNotificationSkipsInconclusiveStatus() {
	suite.conn.txnId = 42

	_, err := suite.cp.OnBootNotification(&core.BootNotificationRequest{})
	suite.NoError(err)
	<-suite.cp.bootNotificationRequestC

	for _, status := range []core.ChargePointStatus{core.ChargePointStatusUnavailable, core.ChargePointStatusPreparing} {
		_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
			ConnectorId: 1,
			Status:      status,
			ErrorCode:   core.NoError,
		})
		suite.NoError(err)
	}
	suite.Equal(0, suite.conn.txnId, "txnId should be cleared")
	suite.True(suite.conn.NeedsAuthentication(), "Preparing after reboot should require authentication")
}

// TestOnBootNotificationKeepsRunningTxn ensures a BootNotification sent on a
// mere reconnect does not clear a transaction that is still running.
func (suite *connTestSuite) TestOnBootNotificationKeepsRunningTxn() {
	suite.conn.txnId = 42

	_, err := suite.cp.OnBootNotification(&core.BootNotificationRequest{})
	suite.NoError(err)
	<-suite.cp.bootNotificationRequestC

	_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusCharging,
		ErrorCode:   core.NoError,
	})
	suite.NoError(err)
	suite.Equal(42, suite.conn.txnId, "running transaction must be kept")

	// the reboot flag is consumed by the first status
	_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusPreparing,
		ErrorCode:   core.NoError,
	})
	suite.NoError(err)
	suite.Equal(42, suite.conn.txnId, "later Preparing must not clear the transaction")
}

// TestOnBootNotificationKeepsFreshTxn ensures a transaction started after the
// BootNotification is not cleared by the first status.
func (suite *connTestSuite) TestOnBootNotificationKeepsFreshTxn() {
	suite.conn.txnId = 42

	_, err := suite.cp.OnBootNotification(&core.BootNotificationRequest{})
	suite.NoError(err)
	<-suite.cp.bootNotificationRequestC

	res, err := suite.conn.OnStartTransaction(&core.StartTransactionRequest{
		ConnectorId: 1,
		IdTag:       "rfid",
	})
	suite.NoError(err)

	_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusPreparing,
		ErrorCode:   core.NoError,
	})
	suite.NoError(err)
	suite.Equal(res.TransactionId, suite.conn.txnId, "fresh transaction must be kept")
	suite.False(suite.conn.NeedsAuthentication(), "fresh transaction must not require authentication")
}

// TestOnStatusNotificationKeepsActiveTxn ensures that an active transaction is
// not cleared by transient status notifications other than Available.
func (suite *connTestSuite) TestOnStatusNotificationKeepsActiveTxn() {
	suite.conn.txnId = 42
	suite.conn.idTag = "active"

	for _, status := range []core.ChargePointStatus{
		core.ChargePointStatusCharging,
		core.ChargePointStatusSuspendedEV,
		core.ChargePointStatusSuspendedEVSE,
		core.ChargePointStatusFinishing,
	} {
		_, err := suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
			ConnectorId: 1,
			Status:      status,
			ErrorCode:   core.NoError,
			Timestamp:   types.NewDateTime(suite.clock.Now()),
		})
		suite.NoError(err)
		suite.Equalf(42, suite.conn.txnId, "txnId must survive %s", status)
		suite.Equalf("active", suite.conn.idTag, "idTag must survive %s", status)
		suite.clock.Add(time.Second)
	}
}

// TestOnStatusNotificationKeepsTxnOnIgnoredAvailable ensures we do not clear
// transaction state when an Available notification is rejected due to an
// outdated timestamp (i.e. the cached status remains the current one).
func (suite *connTestSuite) TestOnStatusNotificationKeepsTxnOnIgnoredAvailable() {
	// prime with a recent Charging status
	_, err := suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusCharging,
		ErrorCode:   core.NoError,
		Timestamp:   types.NewDateTime(suite.clock.Now()),
	})
	suite.NoError(err)
	suite.conn.txnId = 42
	suite.conn.idTag = "active"

	// out-of-order Available with an older timestamp must be ignored
	// and must not clear the running transaction
	_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusAvailable,
		ErrorCode:   core.NoError,
		Timestamp:   types.NewDateTime(suite.clock.Now().Add(-time.Minute)),
	})
	suite.NoError(err)
	suite.Equal(42, suite.conn.txnId, "txnId must survive ignored Available")
	suite.Equal("active", suite.conn.idTag, "idTag must survive ignored Available")
}

// meterValues feeds the given samples as a single MeterValues message
func (suite *connTestSuite) meterValues(samples ...types.SampledValue) {
	_, err := suite.conn.OnMeterValues(&core.MeterValuesRequest{
		ConnectorId: 1,
		MeterValue: []types.MeterValue{{
			Timestamp:    types.NewDateTime(suite.clock.Now()),
			SampledValue: samples,
		}},
	})
	suite.NoError(err)
}

func energySample(value string, ctx types.ReadingContext) types.SampledValue {
	return types.SampledValue{
		Value:     value,
		Context:   ctx,
		Measurand: types.MeasurandEnergyActiveImportRegister,
		Unit:      types.UnitOfMeasureWh,
	}
}

// Some chargers (e.g. Growatt THOR) report the same measurand twice in a single
// MeterValues message: the live Sample.Periodic value next to a static
// Transaction.Begin snapshot that never changes. The live reading must win,
// regardless of the order the samples appear in.
func (suite *connTestSuite) TestOnMeterValuesBoundaryContextLast() {
	suite.meterValues(
		energySample("241010", types.ReadingContextSamplePeriodic),
		energySample("240970", types.ReadingContextTransactionBegin),
	)

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(241.010, res, "live reading must not be shadowed by the boundary snapshot")
}

func (suite *connTestSuite) TestOnMeterValuesBoundaryContextFirst() {
	suite.meterValues(
		energySample("240970", types.ReadingContextTransactionBegin),
		energySample("241010", types.ReadingContextSamplePeriodic),
	)

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(241.010, res, "live reading must not be shadowed by the boundary snapshot")
}

// Huawei SCharger reports a zero energy register outside transactions
func (suite *connTestSuite) TestOnMeterValuesIgnoreZeroEnergy() {
	suite.meterValues(energySample("0.00", types.ReadingContextTrigger))

	_, err := suite.conn.TotalEnergy()
	suite.ErrorIs(err, api.ErrNotAvailable, "zero must not be stored")

	suite.meterValues(energySample("537960", types.ReadingContextTransactionBegin))

	suite.clock.Add(time.Hour)
	suite.meterValues(energySample("0.00", types.ReadingContextTrigger))
	suite.False(suite.conn.isMeterTimeout(), "zero must still update meter freshness")

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(537.960, res, "zero must not overwrite known energy")
}

func (suite *connTestSuite) TestOnMeterValuesIgnoreZeroPhaseEnergy() {
	phase := func(value string, p types.Phase) types.SampledValue {
		s := energySample(value, types.ReadingContextSamplePeriodic)
		s.Phase = p
		return s
	}

	suite.meterValues(phase("1000", types.PhaseL1), phase("2000", types.PhaseL2), phase("3000", types.PhaseL3))
	suite.meterValues(phase("0", types.PhaseL1), phase("0", types.PhaseL2), phase("0", types.PhaseL3))

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(6.0, res, "zero must not overwrite known phase energy")
}

func (suite *connTestSuite) startTransactionAt(ts time.Time, meterStart int) {
	_, err := suite.conn.OnStartTransaction(&core.StartTransactionRequest{
		ConnectorId: 1,
		IdTag:       "rfid",
		MeterStart:  meterStart,
		Timestamp:   types.NewDateTime(ts),
	})
	suite.NoError(err)
}

// ABB Terra AC resets the energy register per transaction
func (suite *connTestSuite) TestOnStartTransactionResetsEnergy() {
	suite.meterValues(energySample("18367", types.ReadingContextTrigger))

	suite.clock.Add(time.Minute)
	suite.startTransactionAt(suite.clock.Now(), 0)

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.Equal(0.0, res, "meterStart must reset the register")

	suite.meterValues(energySample("0", types.ReadingContextTransactionBegin))
	suite.clock.Add(time.Minute)
	suite.meterValues(energySample("24", types.ReadingContextSamplePeriodic))

	res, err = suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.Equal(0.024, res)
}

func (suite *connTestSuite) TestOnStartTransactionIgnoresQueuedMeterStart() {
	suite.meterValues(energySample("18367", types.ReadingContextTrigger))
	suite.startTransactionAt(suite.clock.Now().Add(-time.Hour), 12000)

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.Equal(18.367, res, "outdated meterStart must not overwrite the register")
}

func (suite *connTestSuite) TestOnStartTransactionAfterIdle() {
	suite.meterValues(energySample("18367", types.ReadingContextTrigger))

	suite.clock.Add(time.Hour)
	suite.startTransactionAt(suite.clock.Now(), 0)

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err, "meterStart must be readable despite stale meter values")
	suite.Equal(0.0, res)

	_, err = suite.conn.CurrentPower()
	suite.ErrorIs(err, api.ErrTimeout, "meterStart must not refresh other measurements")

	suite.clock.Add(time.Hour)
	_, err = suite.conn.TotalEnergy()
	suite.ErrorIs(err, api.ErrTimeout, "meterStart must expire like a meter value")
}

func (suite *connTestSuite) TestOnStartTransactionRejectsDelayedEnergy() {
	start := suite.clock.Now()
	suite.meterValuesAt(start.Add(-time.Hour), energySample("18000", types.ReadingContextTrigger))
	suite.startTransactionAt(start, 0)

	suite.meterValuesAt(start.Add(-time.Minute), energySample("18367", types.ReadingContextSamplePeriodic))

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.Equal(0.0, res, "energy sampled before meterStart must not replace it")
}

func (suite *connTestSuite) TestOnStartTransactionIgnoresUnrelatedSamples() {
	start := suite.clock.Now()
	suite.meterValuesAt(start.Add(-time.Hour), energySample("18367", types.ReadingContextTrigger))

	power := types.SampledValue{Value: "0", Measurand: types.MeasurandPowerActiveImport, Unit: types.UnitOfMeasureW}
	suite.meterValuesAt(start.Add(time.Second), power)
	suite.startTransactionAt(start, 0)

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.Equal(0.0, res, "newer non-energy samples must not block meterStart")
}

func (suite *connTestSuite) TestOnStartTransactionKeepsPhaseEnergy() {
	phase := func(value string, p types.Phase) types.SampledValue {
		s := energySample(value, types.ReadingContextSamplePeriodic)
		s.Phase = p
		return s
	}

	suite.meterValues(phase("1000", types.PhaseL1), phase("2000", types.PhaseL2), phase("3000", types.PhaseL3))

	suite.clock.Add(time.Minute)
	suite.startTransactionAt(suite.clock.Now(), 6000)
	suite.clock.Add(time.Minute)
	suite.meterValues(phase("1100", types.PhaseL1), phase("2000", types.PhaseL2), phase("3000", types.PhaseL3))

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.Equal(6.1, res, "meterStart must not shadow phase registers")
}

// meterValuesAt feeds the given samples with an explicit charger-side timestamp
func (suite *connTestSuite) meterValuesAt(ts time.Time, samples ...types.SampledValue) {
	_, err := suite.conn.OnMeterValues(&core.MeterValuesRequest{
		ConnectorId: 1,
		MeterValue: []types.MeterValue{{
			Timestamp:    types.NewDateTime(ts),
			SampledValue: samples,
		}},
	})
	suite.NoError(err)
}

// Charger sample timestamps may lag behind local time (Mennekes AMTRON: 6-7s).
// Freshness must be measured on receipt or the watchdog re-triggers meter
// values on every tick once the lag approaches the meter interval (#32236).
func (suite *connTestSuite) TestOnMeterValuesLaggingTimestamp() {
	suite.conn.meterInterval = 10 * time.Second
	suite.clock.Add(time.Hour)

	suite.meterValuesAt(suite.clock.Now().Add(-7*time.Second), energySample("241010", types.ReadingContextSamplePeriodic))
	suite.clock.Add(5 * time.Second)
	suite.Less(suite.clock.Since(suite.conn.meterUpdated), suite.conn.meterInterval, "lagging timestamp must not expire fresh meter values")

	// samples older than the last applied one are still ignored
	suite.meterValuesAt(suite.clock.Now().Add(-time.Minute), energySample("240970", types.ReadingContextSamplePeriodic))
	res, err := suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(241.010, res, "stale sample must not overwrite newer reading")
}

// chargers reporting the transaction's start value only as Transaction.Begin
// must keep it as there is no live reading to prefer over it
func (suite *connTestSuite) TestOnMeterValuesBoundaryContextOnly() {
	suite.meterValues(energySample("240970", types.ReadingContextTransactionBegin))

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err, "TotalEnergy")
	suite.Equal(240.970, res, "boundary snapshot must be applied when no live reading is present")
}

func (suite *connTestSuite) TestOnStopTransactionResetsReportedPower() {
	suite.conn.meterUpdated = suite.clock.Now()

	// Set some power
	suite.conn.measurements[types.MeasurandPowerActiveImport+".L1-N"] = types.SampledValue{Value: "1"}
	suite.conn.measurements[types.MeasurandPowerActiveImport+".L2-N"] = types.SampledValue{Value: "1"}
	suite.conn.measurements[types.MeasurandPowerActiveImport+".L3-N"] = types.SampledValue{Value: "1"}

	res, err := suite.conn.CurrentPower()
	suite.NoError(err, "CurrentPower")
	suite.Equal(res, 3.0, "CurrentPower")

	// set powers to zero
	suite.conn.OnStopTransaction(&core.StopTransactionRequest{})

	res, err = suite.conn.CurrentPower()
	suite.NoError(err, "CurrentPower")
	suite.Equal(res, 0.0, "CurrentPower")
}

func (suite *connTestSuite) TestOnStopTransactionUpdatesEnergy() {
	suite.conn.measurements[types.MeasurandEnergyActiveImportRegister] = types.SampledValue{Value: "1899.53", Unit: types.UnitOfMeasureKWh}

	suite.conn.startTransaction(1, &core.StartTransactionRequest{IdTag: "evcc", MeterStart: 1899530})
	suite.conn.OnStopTransaction(&core.StopTransactionRequest{TransactionId: 1, MeterStop: 1899600})

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.InDelta(1899.6, res, 1e-9)

	// lower readings are ignored
	suite.conn.OnStopTransaction(&core.StopTransactionRequest{TransactionId: 1, MeterStop: 1000})

	res, err = suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.InDelta(1899.6, res, 1e-9)
}

func (suite *connTestSuite) TestOnStatusChange() {
	var calls int
	suite.conn.OnStatusChange(func() { calls++ })

	now := suite.clock.Now()
	status := func(s core.ChargePointStatus, errorCode core.ChargePointErrorCode, d time.Duration) {
		_, err := suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
			ConnectorId: 1,
			Status:      s,
			ErrorCode:   errorCode,
			Timestamp:   types.NewDateTime(now.Add(d)),
		})
		suite.NoError(err)
	}

	for _, tc := range []struct {
		status    core.ChargePointStatus
		errorCode core.ChargePointErrorCode
		d         time.Duration
		calls     int
	}{
		{core.ChargePointStatusAvailable, core.NoError, 0, 1},
		{core.ChargePointStatusPreparing, core.NoError, time.Second, 2},
		{core.ChargePointStatusCharging, core.NoError, 2 * time.Second, 3},
		{core.ChargePointStatusAvailable, core.NoError, -time.Second, 3}, // outdated
		{core.ChargePointStatusSuspendedEV, core.NoError, 3 * time.Second, 4},
		{core.ChargePointStatusSuspendedEVSE, core.NoError, 4 * time.Second, 4},       // same class
		{core.ChargePointStatusSuspendedEVSE, core.GroundFailure, 5 * time.Second, 4}, // warning, same class
		{core.ChargePointStatusFaulted, core.GroundFailure, 5500 * time.Millisecond, 5},
		{core.ChargePointStatusAvailable, core.NoError, 6 * time.Second, 6},
	} {
		status(tc.status, tc.errorCode, tc.d)
		suite.Equal(tc.calls, calls, "%s %s", tc.status, tc.errorCode)
	}
}

func (suite *connTestSuite) TestOnMeterValuesIgnoresStoppedTxn() {
	_, err := suite.conn.OnStopTransaction(&core.StopTransactionRequest{TransactionId: 42})
	suite.NoError(err)

	_, err = suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusSuspendedEVSE,
		ErrorCode:   core.NoError,
	})
	suite.NoError(err)

	txnId := 42
	_, err = suite.conn.OnMeterValues(&core.MeterValuesRequest{ConnectorId: 1, TransactionId: &txnId})
	suite.NoError(err)
	suite.Equal(0, suite.conn.txnId, "stopped transaction must not be recovered")

	txnId = 43
	_, err = suite.conn.OnMeterValues(&core.MeterValuesRequest{ConnectorId: 1, TransactionId: &txnId})
	suite.NoError(err)
	suite.Equal(43, suite.conn.txnId, "unknown transaction should be recovered")
}

func (suite *connTestSuite) TestStopAfterAvailableIgnoresStoppedTxn() {
	suite.startTransactionAt(suite.clock.Now(), 0)
	txnId := suite.conn.txnId
	suite.NotZero(txnId)

	status := func(s core.ChargePointStatus) {
		suite.clock.Add(time.Second)
		_, err := suite.cp.OnStatusNotification(&core.StatusNotificationRequest{
			ConnectorId: 1,
			Status:      s,
			ErrorCode:   core.NoError,
			Timestamp:   types.NewDateTime(suite.clock.Now()),
		})
		suite.NoError(err)
	}

	// Available arrives before StopTransaction
	status(core.ChargePointStatusAvailable)
	suite.Equal(0, suite.conn.txnId)

	_, err := suite.cp.OnStopTransaction(&core.StopTransactionRequest{TransactionId: txnId, MeterStop: 1000})
	suite.NoError(err)

	status(core.ChargePointStatusSuspendedEVSE)
	_, err = suite.cp.OnMeterValues(&core.MeterValuesRequest{ConnectorId: 1, TransactionId: &txnId})
	suite.NoError(err)
	suite.Equal(0, suite.conn.txnId, "stopped transaction must not be recovered")
}

func (suite *connTestSuite) TestLateStopKeepsNewTxn() {
	suite.startTransactionAt(suite.clock.Now(), 0)
	oldTxn := suite.conn.txnId

	suite.clock.Add(time.Second)
	_, err := suite.cp.OnStatusNotification(&core.StatusNotificationRequest{
		ConnectorId: 1,
		Status:      core.ChargePointStatusAvailable,
		ErrorCode:   core.NoError,
		Timestamp:   types.NewDateTime(suite.clock.Now()),
	})
	suite.NoError(err)

	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 0)
	newTxn := suite.conn.txnId
	suite.NotEqual(oldTxn, newTxn)

	_, err = suite.cp.OnStopTransaction(&core.StopTransactionRequest{TransactionId: oldTxn, MeterStop: 1000})
	suite.NoError(err)
	suite.Equal(newTxn, suite.conn.txnId, "late stop of a cleared transaction must not end the new one")
}

// TestErrorStatus covers error codes: a warning unless Faulted, and a Faulted connector
// that keeps charging through its error
func (suite *connTestSuite) TestErrorStatus() {
	for _, tc := range []struct {
		name      string
		status    core.ChargePointStatus
		errorCode core.ChargePointErrorCode
		txn       int
		power     string
		expected  core.ChargePointStatus // empty for error
	}{
		{"warning", core.ChargePointStatusCharging, core.PowerMeterFailure, 1, "6900", core.ChargePointStatusCharging},
		{"faulted charging", core.ChargePointStatusFaulted, core.OtherError, 1, "6900", core.ChargePointStatusCharging},
		{"faulted without error code", core.ChargePointStatusFaulted, core.NoError, 1, "6900", core.ChargePointStatusCharging},
		{"faulted suspended", core.ChargePointStatusFaulted, core.OtherError, 1, "0", core.ChargePointStatusSuspendedEV},
		{"faulted without transaction", core.ChargePointStatusFaulted, core.GroundFailure, 0, "", ""},
	} {
		suite.Run(tc.name, func() {
			suite.SetupTest()

			_, err := suite.conn.OnStatusNotification(&core.StatusNotificationRequest{
				ConnectorId: 1,
				Status:      tc.status,
				ErrorCode:   tc.errorCode,
				Timestamp:   types.NewDateTime(suite.clock.Now()),
			})
			suite.Require().NoError(err)

			suite.conn.txnId = tc.txn
			if tc.power != "" {
				suite.conn.measurements[types.MeasurandPowerActiveImport] = types.SampledValue{Value: tc.power}
				suite.conn.meterUpdated = suite.clock.Now()
			}

			status, err := suite.conn.Status()
			if tc.expected == "" {
				suite.Error(err)
				return
			}
			suite.NoError(err)
			suite.Equal(tc.expected, status)
			suite.Equal(tc.status == core.ChargePointStatusFaulted, suite.conn.Faulted())
		})
	}
}

// Phoenix Contact with MeterValueSendTotalEnergy=false reports meter totals in
// Start/StopTransaction but session-relative MeterValues
func (suite *connTestSuite) TestSessionEnergyRegister() {
	suite.cp.sessionEnergy.Store(true)

	totalEnergy := func(expected float64, msg string) {
		res, err := suite.conn.TotalEnergy()
		suite.NoError(err)
		suite.InDelta(expected, res, 1e-9, msg)
	}

	suite.meterValues(energySample("8628", types.ReadingContextTrigger))
	_, err := suite.conn.TotalEnergy()
	suite.ErrorIs(err, api.ErrNotAvailable, "relative register without meterStart")

	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 1788889)
	totalEnergy(1788.889, "meterStart")

	// added even within the margin of the detection
	suite.clock.Add(time.Minute)
	suite.meterValues(energySample("1788500", types.ReadingContextSamplePeriodic))
	totalEnergy(3577.389, "register counted per transaction")
}

// Phoenix Contact reports the meter total as meterStart but counts MeterValues per transaction
func (suite *connTestSuite) TestRelativeEnergyRegister() {
	totalEnergy := func(expected float64, msg string) {
		res, err := suite.conn.TotalEnergy()
		suite.NoError(err)
		suite.InDelta(expected, res, 1e-9, msg)
	}

	suite.meterValues(energySample("12264", types.ReadingContextTrigger))

	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 1788889)
	totalEnergy(1788.889, "meterStart")

	suite.clock.Add(time.Second)
	suite.meterValues(energySample("0", types.ReadingContextTransactionBegin))
	totalEnergy(1788.889, "zero")

	suite.clock.Add(time.Minute)
	suite.meterValues(energySample("840", types.ReadingContextSamplePeriodic))
	totalEnergy(1789.729, "relative register")

	_, err := suite.conn.OnStopTransaction(&core.StopTransactionRequest{MeterStop: 1789729})
	suite.NoError(err)
	totalEnergy(1789.729, "meterStop")

	suite.clock.Add(time.Second)
	suite.meterValues(energySample("840", types.ReadingContextTrigger))
	totalEnergy(1789.729, "relative register after stop")

	// next transaction starts a new offset
	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 1789729)
	suite.clock.Add(time.Minute)
	suite.meterValues(energySample("100", types.ReadingContextSamplePeriodic))
	totalEnergy(1789.829, "next transaction")
}

func (suite *connTestSuite) TestAbsoluteEnergyRegisterRounding() {
	suite.meterValues(energySample("1788889", types.ReadingContextTrigger))

	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 1788889)

	suite.clock.Add(time.Minute)
	sample := energySample("1788.88", types.ReadingContextSamplePeriodic)
	sample.Unit = types.UnitOfMeasureKWh
	suite.meterValues(sample)

	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.Equal(1788.88, res, "rounded absolute register must not get an offset")
}

func (suite *connTestSuite) totalEnergy(expected float64, msg string) {
	suite.T().Helper()
	res, err := suite.conn.TotalEnergy()
	suite.NoError(err)
	suite.InDelta(expected, res, 1e-9, msg)
}

// a delayed sample older than meterStart must not switch to the session-relative interpretation
func (suite *connTestSuite) TestStaleSampleKeepsAbsoluteEnergy() {
	t0 := suite.clock.Now()
	suite.meterValuesAt(t0, energySample("5000000", types.ReadingContextTrigger))

	suite.startTransactionAt(t0.Add(2*time.Second), 5000000)
	suite.meterValuesAt(t0.Add(time.Second), energySample("1000", types.ReadingContextSamplePeriodic))

	suite.meterValuesAt(t0.Add(time.Minute), energySample("5010000", types.ReadingContextSamplePeriodic))
	suite.totalEnergy(5010, "absolute register")
}

// a StartTransaction queued while offline still defines the transaction's baseline
func (suite *connTestSuite) TestQueuedStartTransactionBaseline() {
	t0 := suite.clock.Now()
	suite.meterValuesAt(t0.Add(time.Second), energySample("1788900", types.ReadingContextTrigger))

	suite.startTransactionAt(t0, 1788889)
	suite.totalEnergy(1788.9, "newer register kept")

	suite.meterValuesAt(t0.Add(time.Minute), energySample("840", types.ReadingContextSamplePeriodic))
	suite.totalEnergy(1789.729, "relative register")
}

// session-relative phase registers are summed and meterStart is added once
func (suite *connTestSuite) TestSessionEnergyPhaseRegisters() {
	suite.cp.sessionEnergy.Store(true)

	suite.startTransactionAt(suite.clock.Now(), 1788889)
	suite.totalEnergy(1788.889, "meterStart")

	phase := func(p types.Phase) types.SampledValue {
		s := energySample("100", types.ReadingContextSamplePeriodic)
		s.Phase = p
		return s
	}

	suite.clock.Add(time.Minute)
	suite.meterValues(phase(types.PhaseL1), phase(types.PhaseL2), phase(types.PhaseL3))
	suite.totalEnergy(1789.189, "phase registers")
}

func (suite *connTestSuite) txnMeterValues(txnId int, samples ...types.SampledValue) {
	_, err := suite.conn.OnMeterValues(&core.MeterValuesRequest{
		ConnectorId:   1,
		TransactionId: &txnId,
		MeterValue: []types.MeterValue{{
			Timestamp:    types.NewDateTime(suite.clock.Now()),
			SampledValue: samples,
		}},
	})
	suite.NoError(err)
}

// ABB Terra AC reports the lifetime total every quarter hour without transactionId,
// next to the register of the running transaction
func (suite *connTestSuite) TestClockEnergyIgnoredDuringTxn() {
	lifetime := energySample("2050275", types.ReadingContextSampleClock)
	lifetime.Unit = ""

	suite.meterValues(energySample("19396", types.ReadingContextTrigger))

	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 0)

	suite.clock.Add(time.Second)
	suite.txnMeterValues(suite.conn.txnId, energySample("0", types.ReadingContextSamplePeriodic))

	suite.clock.Add(time.Second)
	suite.meterValues(lifetime)
	suite.totalEnergy(0, "paused")

	suite.clock.Add(time.Second)
	suite.txnMeterValues(suite.conn.txnId, energySample("30", types.ReadingContextSamplePeriodic))
	suite.totalEnergy(0.03, "charging")

	suite.clock.Add(time.Second)
	suite.meterValues(lifetime)
	suite.totalEnergy(0.03, "lifetime total while charging")
}

// clock-aligned totals are the only live source if the transaction delivers none of its own
func (suite *connTestSuite) TestClockEnergyKeptWithoutTxnSamples() {
	suite.meterValues(energySample("5000000", types.ReadingContextSampleClock))

	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 5000000)
	suite.txnMeterValues(suite.conn.txnId, energySample("5000000", types.ReadingContextTransactionBegin))

	suite.clock.Add(time.Minute)
	suite.meterValues(energySample("5010000", types.ReadingContextSampleClock))
	suite.totalEnergy(5010, "clock-aligned total")

	// samples of a previous transaction must not affect the next one
	suite.txnMeterValues(suite.conn.txnId, energySample("5011000", types.ReadingContextSamplePeriodic))
	suite.clock.Add(time.Second)
	suite.startTransactionAt(suite.clock.Now(), 5011000)

	suite.clock.Add(time.Minute)
	suite.meterValues(energySample("5020000", types.ReadingContextSampleClock))
	suite.totalEnergy(5020, "clock-aligned total in next transaction")
}
