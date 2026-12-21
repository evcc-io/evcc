package datahub

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const vin = "SADHA2B10M1000000"

func provider(t *testing.T) (*Connector, *Provider) {
	t.Helper()

	conn := NewConnector(util.NewLogger("test"), t.Name(), nil, "acc", "user")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	return conn, NewProvider(ctx, conn, vin)
}

func TestStreamDuplicates(t *testing.T) {
	conn, p := provider(t)

	// recorded stream: range in km and miles, same timestamp
	conn.handle("account/acc/vehicles/"+vin+"/ev", []byte(`[
		{"vssIdentifier":"Vehicle.Powertrain.TractionBattery.Range","signalValue":"180","signalTimestamp":"1797368868534","signalName":"Powertrain.TractionBattery.Range","dataType":"int32","unit":"km"},
		{"vssIdentifier":"Vehicle.Powertrain.TractionBattery.Range","signalValue":"112","signalTimestamp":"1797368868534","signalName":"Powertrain.TractionBattery.Range","dataType":"int32","unit":"km"},
		{"vssIdentifier":"Vehicle.Powertrain.TractionBattery.StateOfCharge.Displayed","signalValue":"47","signalTimestamp":"1797368868534","signalName":"Powertrain.TractionBattery.StateOfCharge.Displayed","dataType":"int32","unit":"percent"},
		{"vssIdentifier":"Vehicle.Powertrain.TractionBattery.Charging.ChargeLimit","signalValue":"100","signalTimestamp":"1797368868534","signalName":"Powertrain.TractionBattery.Charging.ChargeLimit","dataType":"int32","unit":"SOC"},
		{"vssIdentifier":"Vehicle.Powertrain.TractionBattery.Charging.Status","signalValue":"NOTCONNECTED","signalTimestamp":"1797368868534","signalName":"Powertrain.TractionBattery.Charging.Status","dataType":"string","unit":"none"}
	]`))

	rng, err := p.Range()
	require.NoError(t, err)
	assert.Equal(t, int64(180), rng)

	soc, err := p.Soc()
	require.NoError(t, err)
	assert.Equal(t, 47.0, soc)

	limit, err := p.GetLimitSoc()
	require.NoError(t, err)
	assert.Equal(t, int64(100), limit)

	status, err := p.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusA, status)

	// single messages, newer reading replaces, older is ignored
	conn.handle("account/acc/vehicles/"+vin+"/ev", []byte(`{"signalName":"Powertrain.TractionBattery.Range","signalValue":"170","signalTimestamp":"1797368900000"}`))
	conn.handle("account/acc/vehicles/"+vin+"/ev", []byte(`{"signalName":"Powertrain.TractionBattery.Range","signalValue":"200","signalTimestamp":"1797368000000"}`))

	rng, err = p.Range()
	require.NoError(t, err)
	assert.Equal(t, int64(170), rng)
}

func TestStreamOtherVehicle(t *testing.T) {
	conn, p := provider(t)

	conn.handle("account/acc/vehicles/OTHER/ev", []byte(`{"signalName":"Powertrain.TractionBattery.StateOfCharge.Displayed","signalValue":"47"}`))

	_, err := p.Soc()
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestStatus(t *testing.T) {
	for _, tc := range []struct {
		value  string
		status api.ChargeStatus
		err    bool
	}{
		{"NOTCONNECTED", api.StatusA, false},
		{"INITIALIZATION", api.StatusB, false},
		{"PAUSED", api.StatusB, false},
		{"WAITINGTOCHARGE", api.StatusB, false},
		{"FULLYCHARGED", api.StatusB, false},
		{"CHARGING", api.StatusC, false},
		{"BULKCHARGED", api.StatusC, false},
		{"No Message", api.StatusNone, true},
		{"FAULT", api.StatusNone, true},
		{"FOO", api.StatusNone, true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			p := &Provider{signals: make(map[string]Signal), received: make(map[string]time.Time)}
			p.update([]Signal{{Name: keyStatus, Value: tc.value}})

			status, err := p.Status()
			assert.Equal(t, tc.status, status)
			assert.Equal(t, tc.err, err != nil)
		})
	}
}

func TestLimitSocUnset(t *testing.T) {
	p := &Provider{signals: make(map[string]Signal), received: make(map[string]time.Time)}
	p.update([]Signal{{Name: keyLimitSoc, Value: "-1"}})

	_, err := p.GetLimitSoc()
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestParsePrivateKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	pk := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	pk1 := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))

	file := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(file, []byte(pk), 0o600))

	for name, s := range map[string]string{
		"pkcs8":      pk,
		"pkcs1":      pk1,
		"singleline": strings.ReplaceAll(pk, "\n", " "),
		"file":       file,
	} {
		t.Run(name, func(t *testing.T) {
			res, err := ParsePrivateKey(s)
			require.NoError(t, err)
			assert.True(t, key.Equal(res))
		})
	}
}

func TestAssertion(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	v := &identity{clientID: "client", key: key, uri: TokenURL}

	s, err := v.assertion()
	require.NoError(t, err)

	parts := strings.Split(s, ".")
	require.Len(t, parts, 3)
}

func TestUntimestampedSignal(t *testing.T) {
	p := &Provider{signals: make(map[string]Signal), received: make(map[string]time.Time)}
	p.update([]Signal{{Name: keySoc, Value: "50", Timestamp: MilliTime{time.Now().Add(-time.Hour)}}})
	p.update([]Signal{{Name: keySoc, Value: "60"}})
	// an older reading delivered late must not replace the untimestamped one
	p.update([]Signal{{Name: keySoc, Value: "40", Timestamp: MilliTime{time.Now().Add(-time.Minute)}}})

	soc, err := p.Soc()
	require.NoError(t, err)
	assert.Equal(t, 60.0, soc)
}

func TestConnectorLifecycle(t *testing.T) {
	conn := NewConnector(util.NewLogger("test"), t.Name(), nil, "acc", "user")

	un1 := conn.Subscribe("vin1", func([]Signal) {})
	un2 := conn.Subscribe("VIN2", func([]Signal) {})
	require.NotNil(t, conn.cancel)

	un1()
	assert.NotNil(t, conn.cancel, "stopped while a vehicle is subscribed")

	un2()
	assert.Nil(t, conn.cancel, "not stopped after the last vehicle")
	assert.Empty(t, conn.handlers)

	un3 := conn.Subscribe("vin1", func([]Signal) {})
	assert.NotNil(t, conn.cancel, "not restarted")
	un3()
}

func TestConnectorKeyChange(t *testing.T) {
	k1, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	k2, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	log := util.NewLogger("test")
	c1 := NewConnector(log, t.Name(), k1, "acc", "user")

	assert.Same(t, c1, NewConnector(log, t.Name(), k1, "acc", "user"))
	assert.NotSame(t, c1, NewConnector(log, t.Name(), k2, "acc", "user"))
}

func TestStatusExpiry(t *testing.T) {
	conn, p := provider(t)
	conn.handle("account/acc/vehicles/"+vin+"/ev", []byte(`{"signalName":"Powertrain.TractionBattery.Charging.Status","signalValue":"CHARGING","signalTimestamp":"1797368868534"}`))

	status, err := p.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusC, status)

	// short renewal gap
	conn.mu.Lock()
	conn.disconnected()
	conn.mu.Unlock()

	_, err = p.Status()
	require.NoError(t, err)

	// longer outage
	conn.mu.Lock()
	conn.down = time.Now().Add(-2 * outageGrace)
	conn.mu.Unlock()

	_, err = p.Status()
	assert.ErrorIs(t, err, api.ErrNotAvailable)

	// reconnected, but the broker lost the session
	conn.mu.Lock()
	conn.down = time.Time{}
	conn.lost = p.received[keyStatus].Add(time.Nanosecond)
	conn.mu.Unlock()

	_, err = p.Status()
	assert.ErrorIs(t, err, api.ErrNotAvailable)

	// a new status is current again, the system clock may be coarse
	time.Sleep(50 * time.Millisecond)
	conn.handle("account/acc/vehicles/"+vin+"/ev", []byte(`{"signalName":"Powertrain.TractionBattery.Charging.Status","signalValue":"NOTCONNECTED","signalTimestamp":"1797368900000"}`))

	status, err = p.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusA, status)
}

func TestParsePrivateKeyNoLeak(t *testing.T) {
	_, err := ParsePrivateKey("MIIEvQIBADANBgkqhkiG9w0BAQEFAASC")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "MIIE")
}
