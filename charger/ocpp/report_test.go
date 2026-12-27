package ocpp

import (
	"testing"
	"time"

	ocpp16 "github.com/lorenzodonini/ocpp-go/ocpp1.6"
	occore "github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/remotetrigger"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
	"github.com/lorenzodonini/ocpp-go/ocppj"
	"github.com/lorenzodonini/ocpp-go/ws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newUnstartedConnection builds a reportConnection with a real but never-
// dialed ocpp16.ChargePoint - construction alone does no network I/O, so
// cp.IsConnected() is reliably false, letting reconcile()'s disconnected
// early-return be exercised without a live upstream.
func newUnstartedConnection(title string) *reportConnection {
	client := ws.NewClient()
	endpoint := ocppj.NewClient(title, client, nil, nil, occore.Profile, remotetrigger.Profile)
	return &reportConnection{
		title: title,
		cp:    ocpp16.NewChargePoint(title, endpoint, client),
		jobs:  make(chan func(), 16),
	}
}

func TestReportRuleSameConnection(t *testing.T) {
	base := ReportRule{LoadpointTitle: "Carport", UpstreamURL: "wss://a", StationID: "s1", Username: "u", Password: "p"}

	same := base
	same.IdTag = "changed" // idTag doesn't require a reconnect
	assert.True(t, base.sameConnection(same))

	diff := base
	diff.UpstreamURL = "wss://b"
	assert.False(t, base.sameConnection(diff))
}

func TestReportRuleRedacted(t *testing.T) {
	r := ReportRule{Password: "secret", CaCert: "cert-data"}
	red := r.Redacted()
	assert.NotEqual(t, "secret", red.Password)
	assert.NotEqual(t, "cert-data", red.CaCert)
	assert.NotEmpty(t, red.Password)
}

// The report client is a one-way reporter (evcc-io/evcc#32989): its upstream
// is a billing/certification backend, not an access-control authority, so
// remote start/stop is always honestly rejected regardless of connector,
// transaction id, or whether a loadpoint is even configured for this rule.
func TestOnRemoteStartTransactionAlwaysRejected(t *testing.T) {
	handler := &reportHandler{conn: &reportConnection{title: "Carport"}}

	res, err := handler.OnRemoteStartTransaction(&occore.RemoteStartTransactionRequest{IdTag: "tag1"})
	require.NoError(t, err)
	assert.Equal(t, types.RemoteStartStopStatusRejected, res.Status)
}

func TestOnRemoteStopTransactionAlwaysRejected(t *testing.T) {
	txID := 42
	handler := &reportHandler{conn: &reportConnection{title: "Carport", transactionId: &txID}}

	res, err := handler.OnRemoteStopTransaction(&occore.RemoteStopTransactionRequest{TransactionId: 42})
	require.NoError(t, err)
	assert.Equal(t, types.RemoteStartStopStatusRejected, res.Status)
}

func TestOnUnlockConnectorNotSupported(t *testing.T) {
	handler := &reportHandler{conn: &reportConnection{title: "Carport"}}

	res, err := handler.OnUnlockConnector(&occore.UnlockConnectorRequest{ConnectorId: 1})
	require.NoError(t, err)
	assert.Equal(t, occore.UnlockStatusNotSupported, res.Status)
}

// While globally disabled, ApplyReportRules must never start a connection
// (no dial attempt at all - toStart stays empty), but must still keep the
// rules themselves so ReportRules()/status endpoints reflect real config and
// SetReportEnabled(true) has something to reconnect once flipped back on.
func TestApplyReportRulesSkipsConnectionsWhenGloballyDisabled(t *testing.T) {
	reportMu.Lock()
	connections = make(map[int]*reportConnection)
	reportEnabled = false
	reportMu.Unlock()
	t.Cleanup(func() {
		reportMu.Lock()
		reportEnabled = true
		reportMu.Unlock()
	})

	rule := ReportRule{LoadpointTitle: "Carport", UpstreamURL: "wss://a", StationID: "s1", IdTag: "EVCC"}
	ApplyReportRules([]ReportRule{rule})

	reportMu.RLock()
	defer reportMu.RUnlock()
	assert.Empty(t, connections, "no connection should be started while globally disabled")
	assert.Equal(t, []ReportRule{rule}, reportRules, "rules must survive being globally disabled")
}

// Changing a rule's upstream/station must not resurrect the old connection's
// open transaction under the new connection: the old state is scoped to the
// old upstream+station and is deleted once superseded, so restoreLocked on
// the new connection finds nothing and never queues a stop against it.
func TestApplyReportRulesChangingUpstreamDeletesStaleState(t *testing.T) {
	reportMu.Lock()
	connections = make(map[int]*reportConnection)
	reportMu.Unlock()
	t.Cleanup(func() {
		reportMu.Lock()
		for _, conn := range connections {
			conn.close()
		}
		connections = make(map[int]*reportConnection)
		reportMu.Unlock()
	})

	oldRule := ReportRule{LoadpointId: 20, LoadpointTitle: "Carport", UpstreamURL: "ws://old.invalid", StationID: "s1", IdTag: "t"}
	txn := 99
	reportStore.save(reportStateKey(20, oldRule), persistedReportState{TransactionId: &txn, LastWh: 500})

	ApplyReportRules([]ReportRule{oldRule})
	_, ok := reportStore.load(reportStateKey(20, oldRule))
	require.True(t, ok, "state exists for the first rule's own upstream")

	newRule := oldRule
	newRule.UpstreamURL = "ws://new.invalid"
	ApplyReportRules([]ReportRule{newRule})

	_, ok = reportStore.load(reportStateKey(20, oldRule))
	assert.False(t, ok, "old upstream's state must be deleted once superseded")

	conn := connections[20]
	require.NotNil(t, conn)
	conn.mu.Lock()
	defer conn.mu.Unlock()
	assert.Nil(t, conn.transactionId, "new connection must not inherit the old upstream's open transaction")
}

// Removing a rule entirely must delete its persisted state too, so re-adding
// the same upstream later doesn't resurrect a transaction from the session
// that was dropped along with the rule.
func TestApplyReportRulesRemovingRuleDeletesState(t *testing.T) {
	reportMu.Lock()
	connections = make(map[int]*reportConnection)
	reportMu.Unlock()
	t.Cleanup(func() {
		reportMu.Lock()
		for _, conn := range connections {
			conn.close()
		}
		connections = make(map[int]*reportConnection)
		reportMu.Unlock()
	})

	rule := ReportRule{LoadpointId: 21, LoadpointTitle: "Carport", UpstreamURL: "ws://a.invalid", StationID: "s1", IdTag: "t"}
	ApplyReportRules([]ReportRule{rule})

	reportMu.RLock()
	conn := connections[21]
	reportMu.RUnlock()
	conn.mu.Lock()
	conn.persistLocked()
	conn.mu.Unlock()

	_, ok := reportStore.load(reportStateKey(21, rule))
	require.True(t, ok)

	ApplyReportRules(nil)

	_, ok = reportStore.load(reportStateKey(21, rule))
	assert.False(t, ok, "state must be deleted once the rule is removed")
}

// Disabling the master switch tears down connections without discarding
// their state, since SetReportEnabled(true) must resume them exactly as
// configured - unlike an actual rule removal, this is not an orphan.
func TestApplyReportRulesDisablingGloballyKeepsState(t *testing.T) {
	reportMu.Lock()
	connections = make(map[int]*reportConnection)
	reportEnabled = true
	reportMu.Unlock()
	t.Cleanup(func() {
		reportMu.Lock()
		for _, conn := range connections {
			conn.close()
		}
		connections = make(map[int]*reportConnection)
		reportEnabled = true
		reportMu.Unlock()
	})

	rule := ReportRule{LoadpointId: 22, LoadpointTitle: "Carport", UpstreamURL: "ws://a.invalid", StationID: "s1", IdTag: "t"}
	ApplyReportRules([]ReportRule{rule})

	reportMu.RLock()
	conn := connections[22]
	reportMu.RUnlock()
	conn.mu.Lock()
	conn.persistLocked()
	conn.mu.Unlock()

	_, ok := reportStore.load(reportStateKey(22, rule))
	require.True(t, ok)

	reportMu.Lock()
	reportEnabled = false
	reportMu.Unlock()
	ApplyReportRules([]ReportRule{rule})

	_, ok = reportStore.load(reportStateKey(22, rule))
	assert.True(t, ok, "state must survive being paused by the global switch")
}

func TestSessionReporterEnabled(t *testing.T) {
	reportMu.Lock()
	connections = map[int]*reportConnection{5: newUnstartedConnection("Carport")}
	reportMu.Unlock()
	t.Cleanup(func() {
		reportMu.Lock()
		connections = make(map[int]*reportConnection)
		reportMu.Unlock()
	})

	r := SessionReporter{}
	assert.True(t, r.Enabled(5), "loadpoint 5 has a connection")
	assert.False(t, r.Enabled(6), "loadpoint 6 has no rule configured")
}

// PersistReportState must flush the latest in-memory meter value even though
// it only arrived via push (not yet a throttled, successfully sent sample),
// so a restart's restoreLocked doesn't resurrect an older register value.
func TestPersistReportStateFlushesLatestMeterValue(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	conn.rule = ReportRule{LoadpointId: 23, UpstreamURL: "ws://a.invalid", StationID: "s1"}
	reportMu.Lock()
	connections = map[int]*reportConnection{23: conn}
	reportMu.Unlock()
	t.Cleanup(func() {
		reportMu.Lock()
		connections = make(map[int]*reportConnection)
		reportMu.Unlock()
	})

	conn.mu.Lock()
	conn.sessionActive = true
	conn.lastWh = 4242
	conn.lastAt = time.Now()
	conn.mu.Unlock()

	PersistReportState()

	st, ok := reportStore.load(reportStateKey(23, conn.rule))
	require.True(t, ok)
	assert.Equal(t, 4242.0, st.LastWh)
}

func TestApplyReportRulesNoOpForUnconfiguredLoadpoint(t *testing.T) {
	// ReportSessionStart/MeterValue/Stop must be safe no-ops when no rule
	// is configured for the given loadpoint - this is the common case.
	reportMu.Lock()
	connections = make(map[int]*reportConnection)
	reportMu.Unlock()

	assert.NotPanics(t, func() {
		ReportSessionStart(0, 1000)
		ReportMeterValue(0, 500)
		ReportSessionStop(0, 1500)
	})
}

func TestReportSessionLifecycleQueuesEvents(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	reportMu.Lock()
	connections = map[int]*reportConnection{0: conn}
	reportMu.Unlock()

	ReportSessionStart(0, 1000)
	ReportMeterValue(0, 1200)
	ReportSessionStop(0, 1500)

	conn.mu.Lock()
	defer conn.mu.Unlock()
	require.Len(t, conn.events, 3)
	assert.Equal(t, reportEventStart, conn.events[0].kind)
	assert.Equal(t, 1000.0, conn.events[0].wh)
	assert.Equal(t, reportEventMeter, conn.events[1].kind)
	assert.Equal(t, 1200.0, conn.events[1].wh)
	assert.Equal(t, reportEventStop, conn.events[2].kind)
	assert.Equal(t, 1500.0, conn.events[2].wh)
	assert.False(t, conn.sessionActive)
}

// A meter update for a loadpoint with no active reported session (no
// ReportSessionStart yet, or already stopped) must not fabricate session
// state - there's nothing to attach the reading to.
func TestReportMeterValueNoOpWithoutActiveSession(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	reportMu.Lock()
	connections = map[int]*reportConnection{0: conn}
	reportMu.Unlock()

	ReportMeterValue(0, 999)
	conn.mu.Lock()
	defer conn.mu.Unlock()
	assert.False(t, conn.sessionActive)
	assert.Empty(t, conn.events)
}

// A stop for a loadpoint with no active reported session must not queue a
// stop - reconcile would otherwise try to stop a transaction that was never
// started.
func TestReportSessionStopNoOpWithoutActiveSession(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	reportMu.Lock()
	connections = map[int]*reportConnection{0: conn}
	reportMu.Unlock()

	ReportSessionStop(0, 500)
	conn.mu.Lock()
	defer conn.mu.Unlock()
	assert.Empty(t, conn.events)
}

// reconcile must not attempt BootNotification/Authorize/StartTransaction
// against a disconnected connection, and queued events must survive the no-op
// so they are sent in order once a connection is established.
func TestReconcileNoOpWhenDisconnected(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	conn.mu.Lock()
	conn.sessionActive = true
	conn.push(reportEvent{kind: reportEventStart, at: time.Now(), wh: 1000})
	conn.mu.Unlock()

	require.False(t, conn.cp.IsConnected())
	assert.NotPanics(t, conn.reconcile)

	conn.mu.Lock()
	defer conn.mu.Unlock()
	assert.Len(t, conn.events, 1)
	assert.Nil(t, conn.transactionId)
	assert.False(t, conn.booted)
}

// A full queue drops the oldest meter sample first, so session boundaries are kept
func TestReportQueueDropsMeterSamplesFirst(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	conn.mu.Lock()
	defer conn.mu.Unlock()

	conn.push(reportEvent{kind: reportEventStart, at: time.Now(), wh: 1000})
	for i := range maxQueuedEvents {
		conn.push(reportEvent{kind: reportEventMeter, at: time.Now(), wh: float64(i)})
	}
	conn.push(reportEvent{kind: reportEventStop, at: time.Now(), wh: 2000})

	require.Len(t, conn.events, maxQueuedEvents)
	assert.Equal(t, reportEventStart, conn.events[0].kind)
	assert.Equal(t, reportEventStop, conn.events[len(conn.events)-1].kind)
}

// A trigger for a message the report client cannot send is answered honestly, not accepted
func TestTriggerMessageUnsupportedIsNotImplemented(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	h := &reportHandler{conn: conn}

	res, err := h.OnTriggerMessage(remotetrigger.NewTriggerMessageRequest(remotetrigger.MessageTrigger(occore.DataTransferFeatureName)))
	require.NoError(t, err)
	assert.Equal(t, remotetrigger.TriggerMessageStatusNotImplemented, res.Status)
}

// Configuration changes are not applied by the report client, so they must not be accepted
func TestChangeConfigurationNotSupported(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	h := &reportHandler{conn: conn}

	res, err := h.OnChangeConfiguration(occore.NewChangeConfigurationRequest("HeartbeatInterval", "60"))
	require.NoError(t, err)
	assert.Equal(t, occore.ConfigurationStatusNotSupported, res.Status)
}

type memReportStore struct {
	states map[string]persistedReportState
}

func (m *memReportStore) load(key string) (persistedReportState, bool) {
	st, ok := m.states[key]
	return st, ok
}

func (m *memReportStore) save(key string, st persistedReportState) {
	m.states[key] = st
}

func (m *memReportStore) delete(key string) {
	delete(m.states, key)
}

func init() {
	reportStore = &memReportStore{states: map[string]persistedReportState{}}
}

func restoreRule(id int) ReportRule {
	return ReportRule{LoadpointId: id, UpstreamURL: "ws://example.invalid", StationID: "s", IdTag: "t"}
}

// An open transaction outlived the process, so the restart ends it at the last reported value
func TestRestoreEndsOpenTransaction(t *testing.T) {
	at := time.Date(2026, 10, 6, 20, 0, 0, 0, time.UTC)
	txn := 7
	rule := restoreRule(10)
	reportStore.save(reportStateKey(10, rule), persistedReportState{TransactionId: &txn, LastWh: 1500, LastAt: at})

	conn := newReportConnection(rule)
	conn.mu.Lock()
	defer conn.mu.Unlock()
	require.NotNil(t, conn.transactionId)
	assert.Equal(t, 7, *conn.transactionId)
	require.Len(t, conn.events, 1)
	assert.Equal(t, reportEventStop, conn.events[0].kind)
	assert.Equal(t, 1500.0, conn.events[0].wh)
	assert.Equal(t, at, conn.events[0].at)
}

// A start that was already confirmed must not be sent again after a restart
func TestRestoreDoesNotResendConfirmedStart(t *testing.T) {
	at := time.Date(2026, 10, 6, 20, 0, 0, 0, time.UTC)
	txn := 8
	rule := restoreRule(11)
	reportStore.save(reportStateKey(11, rule), persistedReportState{
		TransactionId: &txn,
		LastWh:        200,
		LastAt:        at,
		Events: []persistedEvent{
			{Kind: reportEventStart, At: at, Wh: 100},
			{Kind: reportEventMeter, At: at, Wh: 200},
		},
	})

	conn := newReportConnection(rule)
	conn.mu.Lock()
	defer conn.mu.Unlock()
	require.Len(t, conn.events, 2)
	assert.Equal(t, reportEventMeter, conn.events[0].kind)
	assert.Equal(t, reportEventStop, conn.events[1].kind)
}

// Session boundaries are saved as they are queued, so a restart keeps them
func TestPushPersistsSessionBoundaries(t *testing.T) {
	conn := newUnstartedConnection("Carport")
	conn.rule.LoadpointId = 12
	conn.mu.Lock()
	conn.sessionActive = true
	conn.push(reportEvent{kind: reportEventStart, at: time.Now(), wh: 1000})
	conn.mu.Unlock()

	st, ok := reportStore.load(reportStateKey(12, conn.rule))
	require.True(t, ok)
	require.Len(t, st.Events, 1)
	assert.Equal(t, reportEventStart, st.Events[0].Kind)
	assert.Equal(t, 1000.0, st.Events[0].Wh)
}
