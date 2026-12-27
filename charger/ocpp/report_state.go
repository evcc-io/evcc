package ocpp

import (
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
)

// persistedReportState is what survives a restart: the open transaction, the last
// register value reported for it, and the events not yet confirmed upstream
type persistedReportState struct {
	TransactionId *int             `json:"transactionId,omitempty"`
	LastWh        float64          `json:"lastWh"`
	LastAt        time.Time        `json:"lastAt"`
	Events        []persistedEvent `json:"events,omitempty"`
}

type persistedEvent struct {
	Kind reportEventKind `json:"kind"`
	At   time.Time       `json:"at"`
	Wh   float64         `json:"wh"`
}

// reportStateStore persists the state of each report connection
type reportStateStore interface {
	load(key string) (persistedReportState, bool)
	save(key string, st persistedReportState)
	delete(key string)
}

// reportStore is the store in use; tests replace it
var reportStore reportStateStore = reportSettingsStore{}

type reportSettingsStore struct{}

// reportStateKey scopes persisted state to the loadpoint and to the specific
// upstream connection a rule dials. Changing a rule's upstream or station
// must not resurrect the old connection's open transaction and send its stop
// to the new one, so the upstream identity is part of the key, not just the
// loadpoint id.
func reportStateKey(loadpointId int, rule ReportRule) string {
	sum := sha256.Sum256([]byte(rule.UpstreamURL + "\x00" + rule.StationID))
	return fmt.Sprintf("%s%d.%x", keys.OcppReportState, loadpointId, sum[:8])
}

func (reportSettingsStore) load(key string) (persistedReportState, bool) {
	var st persistedReportState
	if err := settings.Json(key, &st); err != nil {
		return st, false
	}
	return st, true
}

func (reportSettingsStore) save(key string, st persistedReportState) {
	if err := settings.SetJson(key, st); err != nil {
		reportLog.ERROR.Printf("save report state %s: %v", key, err)
	}
}

func (reportSettingsStore) delete(key string) {
	if err := settings.Delete(key); err != nil {
		reportLog.ERROR.Printf("delete report state %s: %v", key, err)
	}
}

// persistLocked saves the connection's state. Caller holds conn.mu.
func (conn *reportConnection) persistLocked() {
	st := persistedReportState{
		TransactionId: conn.transactionId,
		LastWh:        conn.lastWh,
		LastAt:        conn.lastAt,
	}
	for _, ev := range conn.events {
		st.Events = append(st.Events, persistedEvent{Kind: ev.kind, At: ev.at, Wh: ev.wh})
	}
	reportStore.save(reportStateKey(conn.rule.LoadpointId, conn.rule), st)
}

// deleteState removes this connection's persisted state. Called once a
// connection is retired (its rule was removed, or superseded by a different
// upstream/station), so a later rule reusing the loadpoint id - even the same
// upstream, re-added later - never inherits a stale transaction. The
// connection is no longer in the live connections map at this point, so
// conn.rule needs no lock.
func (conn *reportConnection) deleteState() {
	reportStore.delete(reportStateKey(conn.rule.LoadpointId, conn.rule))
}

// restoreLocked reloads the state saved before a restart. A transaction that was
// still open is ended at its last reported value, since the session it belonged
// to ended with the process. Caller holds conn.mu.
func (conn *reportConnection) restoreLocked() {
	st, ok := reportStore.load(reportStateKey(conn.rule.LoadpointId, conn.rule))
	if !ok {
		return
	}

	conn.transactionId = st.TransactionId
	conn.lastWh = st.LastWh
	conn.lastAt = st.LastAt

	for _, ev := range st.Events {
		// a start that was already confirmed must not be sent again
		if ev.Kind == reportEventStart && conn.transactionId != nil {
			continue
		}
		conn.events = append(conn.events, reportEvent{kind: ev.Kind, at: ev.At, wh: ev.Wh})
	}

	if conn.transactionId != nil && !queuesStop(conn.events) {
		conn.events = append(conn.events, reportEvent{kind: reportEventStop, at: st.LastAt, wh: st.LastWh})
	}
}

func queuesStop(events []reportEvent) bool {
	for _, ev := range events {
		if ev.kind == reportEventStop {
			return true
		}
	}
	return false
}
