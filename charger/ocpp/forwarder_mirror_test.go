package ocpp

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/lorenzodonini/ocpp-go/ocppj"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stopMirrorsAndWait stops the mirrors of a charger and waits for their goroutines, so they
// are gone before a test restores the package settings they read
func stopMirrorsAndWait(id string) {
	mirrorsMu.Lock()
	running := slices.Collect(maps.Values(mirrorSessions[id]))
	mirrorsMu.Unlock()

	stopMirrors(id)

	for _, ms := range running {
		<-ms.done
	}
}

// setMirrorRules installs a main upstream and the given reporting services for the charger and reconciles them
func setMirrorRules(t *testing.T, id string, reports ...ForwarderRule) {
	t.Helper()

	rules := []ForwarderRule{{StationID: id, UpstreamURL: "ws://main.invalid"}}
	for _, r := range reports {
		r.StationID = id
		r.Mode = ForwarderModeReport
		rules = append(rules, r)
	}

	forwarderMu.Lock()
	forwarderRules = rules
	forwarderMu.Unlock()

	startMirrors(id)
}

const testMeterFrame = `[2,"m-1","MeterValues",{"connectorId":1,"meterValue":[]}]`

func TestMirrorReceivesCopyAndRejectsCalls(t *testing.T) {
	const id = "mirror-copy-test"

	frames := make(chan []byte, 16)

	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"ocpp1.6"}})
		if err != nil {
			return
		}
		defer c.CloseNow()

		_ = c.Write(r.Context(), websocket.MessageText, []byte(`[2,"srv-1","TriggerMessage",{"requestedMessage":"Heartbeat"}]`))

		for {
			_, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			frames <- data
		}
	}))
	srv.Start()

	cleanup := forwarderTestSetup(t, id)
	defer cleanup()

	setMirrorRules(t, id, ForwarderRule{UpstreamURL: "ws" + strings.TrimPrefix(srv.URL, "http")})
	defer stopMirrorsAndWait(id)

	mirrorCall(id, "MeterValues", []byte(testMeterFrame))

	var boot, meter, rejected bool
	deadline := time.After(5 * time.Second)
	for !(boot && meter && rejected) {
		select {
		case data := <-frames:
			msgType, msgID, action, err := parseOCPPFrame(data)
			require.NoError(t, err)

			switch {
			case msgType == ocppj.CALL && action == "BootNotification":
				boot = true
			case msgType == ocppj.CALL && action == "MeterValues":
				meter = true
			case msgType == ocppj.CALL_ERROR && msgID == "srv-1":
				rejected = true
			}
		case <-deadline:
			t.Fatalf("timeout: boot=%v meter=%v rejected=%v", boot, meter, rejected)
		}
	}
}

func TestMirrorReconcile(t *testing.T) {
	const id = "mirror-reconcile-test"

	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"ocpp1.6"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			if _, _, err := c.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	srv.Start()

	cleanup := forwarderTestSetup(t, id)
	defer cleanup()

	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	a := ForwarderRule{UpstreamURL: url + "/a"}
	b := ForwarderRule{UpstreamURL: url + "/b"}

	setMirrorRules(t, id, a, b)
	defer stopMirrorsAndWait(id)

	count := func() int {
		mirrorsMu.Lock()
		defer mirrorsMu.Unlock()
		return len(mirrorSessions[id])
	}
	assert.Equal(t, 2, count())

	setMirrorRules(t, id, b)
	assert.Equal(t, 1, count())

	setMirrorRules(t, id)
	assert.Equal(t, 0, count())
}

func TestMirrorStatusConnector(t *testing.T) {
	connector, ok := statusConnector([]byte(`[2,"s-1","StatusNotification",{"connectorId":2,"status":"Available"}]`))
	assert.True(t, ok)
	assert.Equal(t, 2, connector)

	_, ok = statusConnector([]byte(`{}`))
	assert.False(t, ok)
}

func TestForwarderRedacted(t *testing.T) {
	rule := ForwarderRule{StationID: "s", UpstreamURL: "ws://a", Password: "secret", CaCert: "pem"}

	redacted := rule.Redacted()
	assert.NotEqual(t, "secret", redacted.Password)
	assert.NotEqual(t, "pem", redacted.CaCert)
	assert.Equal(t, "secret", rule.Password, "original must stay untouched")
}

func TestForwarderEffectiveMode(t *testing.T) {
	for _, tc := range []struct {
		rule ForwarderRule
		mode ForwarderMode
	}{
		{ForwarderRule{}, ForwarderModeControl},
		{ForwarderRule{Mode: ForwarderModeReport}, ForwarderModeReport},
		{ForwarderRule{Mode: ForwarderModeAuthorize}, ForwarderModeAuthorize},
		{ForwarderRule{Mode: ForwarderModeControl}, ForwarderModeControl},
		{ForwarderRule{Mode: "bogus"}, ForwarderModeReport},
	} {
		assert.Equal(t, tc.mode, tc.rule.EffectiveMode(), "%+v", tc.rule)
	}

	assert.True(t, ForwarderRule{Mode: ForwarderModeReport}.Valid())
	assert.True(t, ForwarderRule{}.Valid())
	assert.False(t, ForwarderRule{Mode: "bogus"}.Valid())
}

func TestMeterEnergyWh(t *testing.T) {
	wh, ok := meterEnergyWh([]byte(`[2,"m","MeterValues",{"meterValue":[{"sampledValue":[{"value":"7.5","measurand":"Current.Import"},{"value":"15440.5","measurand":"Energy.Active.Import.Register","unit":"kWh"}]}]}]`))
	assert.True(t, ok)
	assert.InDelta(t, 15440500, wh, 1e-6)

	wh, ok = meterEnergyWh([]byte(`[2,"m","MeterValues",{"meterValue":[{"sampledValue":[{"value":"1200"}]}]}]`))
	assert.True(t, ok, "no measurand means the energy register")
	assert.Equal(t, 1200.0, wh)

	_, ok = meterEnergyWh([]byte(`[2,"m","MeterValues",{"meterValue":[{"sampledValue":[{"value":"5","phase":"L1","measurand":"Energy.Active.Import.Register"}]}]}]`))
	assert.False(t, ok, "per phase values are not the register")

	_, ok = meterEnergyWh([]byte(`[2,"m","MeterValues",{"meterValue":[{"sampledValue":[{"value":"NaN"}]}]}]`))
	assert.False(t, ok)
}

func TestMirrorCount(t *testing.T) {
	ms := &mirrorSession{chargerID: "count-test"}
	meter := func(wh string) []byte {
		return []byte(`[2,"m","MeterValues",{"meterValue":[{"sampledValue":[{"value":"` + wh + `"}]}]}]`)
	}

	now := time.Date(2026, 10, 15, 10, 5, 0, 0, time.UTC)
	ms.count(meter("1000"), now)
	ms.count(meter("1500"), now.Add(time.Minute))
	ms.count([]byte(`[2,"s","StatusNotification",{"connectorId":1}]`), now.Add(2*time.Minute))
	ms.countDisconnect(now.Add(3 * time.Minute))

	assert.Equal(t, 3, ms.counter.messages)
	assert.Equal(t, 2, ms.counter.meterValues)
	assert.Equal(t, 500.0, ms.counter.energyWh, "the first sample has nothing to step from")
	assert.Equal(t, 1, ms.counter.disconnects)

	ms.count(meter("2000"), now.Add(time.Hour))
	assert.Equal(t, 1, ms.counter.messages, "a new hour starts counting again")
	assert.Equal(t, 500.0, ms.counter.energyWh, "the step continues from the previous hour")
	assert.Equal(t, 0, ms.counter.disconnects)

	ms.count(meter("10"), now.Add(time.Hour+time.Minute))
	assert.Equal(t, 500.0, ms.counter.energyWh, "a register reset adds no energy")
	assert.Equal(t, 10.0, ms.counter.lastWh)
}

func TestMirrorNotStartedForDisconnectedCharger(t *testing.T) {
	const id = "mirror-disconnected-test"

	forwarderMu.Lock()
	forwarderRules = []ForwarderRule{{StationID: id, UpstreamURL: "ws://copy.invalid", Mode: ForwarderModeReport}}
	forwarderMu.Unlock()
	defer func() {
		forwarderMu.Lock()
		forwarderRules = nil
		forwarderMu.Unlock()
	}()

	startMirrors(id)

	mirrorsMu.Lock()
	defer mirrorsMu.Unlock()
	assert.Empty(t, mirrorSessions[id])
}

func TestForwarderServices(t *testing.T) {
	rules := []ForwarderRule{
		{StationID: "EVB-1", UpstreamURL: "wss://main.example.com/", Mode: ForwarderModeAuthorize},
		{StationID: "EVB-1", UpstreamURL: "wss://main.example.com", UpstreamStationID: "EVB-1", Mode: ForwarderModeReport}, // the main connection under its effective id
		{StationID: "EVB-1", UpstreamURL: "wss://copy.example.com", Mode: ForwarderModeReport},
		{StationID: "EVB-1", UpstreamURL: "wss://copy.example.com/", UpstreamStationID: "EVB-1", Mode: ForwarderModeReport}, // the same station as the previous one
		{StationID: "EVB-1", UpstreamURL: "wss://copy.example.com", UpstreamStationID: "other", Mode: ForwarderModeReport},
		{StationID: "EVB-1", Mode: ForwarderModeReport}, // no URL
		{StationID: "EVB-1", UpstreamURL: "wss://second.example.com"},
		{StationID: "*", UpstreamURL: "wss://wildcard.example.com", Mode: ForwarderModeReport},
	}

	main, ok, reports := services(rules, "EVB-1")
	require.True(t, ok)
	assert.Equal(t, "wss://main.example.com/", main.UpstreamURL, "the first rule above reporting is the main upstream")
	require.Len(t, reports, 2)
	assert.Equal(t, "wss://copy.example.com", reports[0].UpstreamURL)
	assert.Equal(t, "other", reports[1].UpstreamStationID)

	_, ok, reports = services(rules, "EVB-2")
	assert.False(t, ok, "the wildcard only reports")
	require.Len(t, reports, 1)
	assert.Equal(t, "wss://wildcard.example.com", reports[0].UpstreamURL)

	_, ok, reports = services([]ForwarderRule{{StationID: "EVB-1", UpstreamURL: "wss://a", Mode: ForwarderModeReport}}, "EVB-1")
	assert.False(t, ok, "reporting services alone have no main upstream")
	assert.Len(t, reports, 1)
}

func TestForwarderRuleLegacyReadOnly(t *testing.T) {
	for _, tc := range []struct {
		json string
		mode ForwarderMode
	}{
		{`{"stationId":"s","upstreamUrl":"wss://a","readOnly":true}`, ForwarderModeAuthorize},
		{`{"stationId":"s","upstreamUrl":"wss://a","readOnly":false}`, ForwarderModeControl},
		{`{"stationId":"s","upstreamUrl":"wss://a"}`, ForwarderModeControl},
		{`{"stationId":"s","upstreamUrl":"wss://a","mode":"report","readOnly":true}`, ForwarderModeReport},
	} {
		var rule ForwarderRule
		require.NoError(t, json.Unmarshal([]byte(tc.json), &rule), tc.json)
		assert.Equal(t, tc.mode, rule.Mode, tc.json)
		assert.Equal(t, "wss://a", rule.UpstreamURL, tc.json)

		stored, err := json.Marshal(rule)
		require.NoError(t, err)
		assert.NotContains(t, string(stored), "readOnly", tc.json)
	}
}

func TestForwarderStatusFlat(t *testing.T) {
	const id = "status-flat-test"

	forwarderMu.Lock()
	forwarderRules = []ForwarderRule{
		{StationID: id, UpstreamURL: "wss://billing.example.com/", Mode: ForwarderModeAuthorize},
		{StationID: id, UpstreamURL: "wss://reporting.example.com", Mode: ForwarderModeReport},
	}
	forwarderMu.Unlock()
	defer func() {
		forwarderMu.Lock()
		forwarderRules = nil
		forwarderMu.Unlock()
	}()

	status := GetForwarderStatus()
	require.Len(t, status, 2)

	assert.Equal(t, ForwarderSessionStatus{ChargerID: id, UpstreamURL: "wss://billing.example.com", Mode: ForwarderModeAuthorize}, status[0])
	assert.Equal(t, ForwarderSessionStatus{ChargerID: id, UpstreamURL: "wss://reporting.example.com", Mode: ForwarderModeReport}, status[1])
}

func TestMirrorFrameSuperseded(t *testing.T) {
	status := mirrorFrame{seq: 5, action: "StatusNotification"}
	assert.True(t, status.superseded(5), "covered by the snapshot")
	assert.True(t, status.superseded(9))
	assert.False(t, status.superseded(4), "newer than the snapshot")

	meter := mirrorFrame{seq: 3, action: "MeterValues"}
	assert.False(t, meter.superseded(9), "samples are never replayed")
}

func TestMirrorBacksOffOnInstantDrop(t *testing.T) {
	const id = "mirror-instant-drop-test"

	var conns atomic.Int32

	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"ocpp1.6"}})
		if err != nil {
			return
		}
		conns.Add(1)
		c.CloseNow()
	}))
	srv.Start()

	cleanup := forwarderTestSetup(t, id)
	defer cleanup()

	setMirrorRules(t, id, ForwarderRule{UpstreamURL: "ws" + strings.TrimPrefix(srv.URL, "http")})
	defer stopMirrorsAndWait(id)

	// a backoff that resets on every connect would re-dial about every 10ms
	time.Sleep(time.Second)

	assert.GreaterOrEqual(t, conns.Load(), int32(2))
	assert.Less(t, conns.Load(), int32(30))
}
