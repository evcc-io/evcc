package datahub

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eclipse/paho.golang/paho"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// maxFirstRetry is the longest first backoff, 1s plus 50% jitter
const maxFirstRetry = 1500 * time.Millisecond

type fakeSubscriber struct {
	mu    sync.Mutex
	calls []*paho.Subscribe
	fn    func(call int) (*paho.Suback, error)
}

func (f *fakeSubscriber) Subscribe(_ context.Context, s *paho.Subscribe) (*paho.Suback, error) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	n := len(f.calls)
	f.mu.Unlock()

	return f.fn(n)
}

func (f *fakeSubscriber) topics() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	var res []string
	for _, c := range f.calls {
		for _, s := range c.Subscriptions {
			res = append(res, s.Topic)
		}
	}
	return res
}

func (f *fakeSubscriber) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func granted(_ int) (*paho.Suback, error) {
	return &paho.Suback{Reasons: []byte{1, 1}}, nil
}

func testConnector(t *testing.T) *Connector {
	t.Helper()
	return NewConnector(util.NewLogger("test"), t.Name(), nil, "acc", "user")
}

func TestResubscribeOnConnect(t *testing.T) {
	conn := testConnector(t)
	defer conn.Subscribe("vin1", func([]Signal) {})()
	defer conn.Subscribe("vin2", func([]Signal) {})()

	fake := &fakeSubscriber{fn: granted}
	conn.connected(newSession(t.Context(), fake), false)

	require.Eventually(t, func() bool { return fake.count() == 2 }, time.Second, 10*time.Millisecond)
	assert.ElementsMatch(t, []string{
		"account/acc/vehicles/VIN1/ev", "account/acc/vehicles/VIN1/status",
		"account/acc/vehicles/VIN2/ev", "account/acc/vehicles/VIN2/status",
	}, fake.topics())

	fake.mu.Lock()
	for _, c := range fake.calls {
		for _, s := range c.Subscriptions {
			assert.Equal(t, byte(1), s.QoS)
		}
	}
	fake.mu.Unlock()

	// broker did not resume the session, earlier data may be incomplete
	assert.False(t, conn.Current(time.Now().Add(-time.Second)))
}

func TestSubscribeWhileConnected(t *testing.T) {
	conn := testConnector(t)
	defer conn.Subscribe("vin1", func([]Signal) {})()

	fake := &fakeSubscriber{fn: granted}
	conn.connected(newSession(t.Context(), fake), true)
	require.Eventually(t, func() bool { return fake.count() == 1 }, time.Second, 10*time.Millisecond)

	// resumed session keeps data current
	assert.True(t, conn.Current(time.Now().Add(-time.Second)))

	defer conn.Subscribe("vin2", func([]Signal) {})()
	require.Eventually(t, func() bool { return fake.count() == 2 }, time.Second, 10*time.Millisecond)
}

func TestSubscribeRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := testConnector(t)

		// first attempt times out, the session stays up and the vehicle is retried
		fake := &fakeSubscriber{fn: func(call int) (*paho.Suback, error) {
			if call == 1 {
				return nil, context.DeadlineExceeded
			}
			return granted(call)
		}}
		conn.connected(newSession(t.Context(), fake), true)

		defer conn.Subscribe("vin1", func([]Signal) {})()
		synctest.Wait()
		require.Equal(t, 1, fake.count())

		time.Sleep(maxFirstRetry)
		synctest.Wait()
		require.Equal(t, 2, fake.count())

		conn.mu.Lock()
		assert.NotNil(t, conn.session)
		conn.mu.Unlock()
	})
}

func TestSubscribeRetryStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := testConnector(t)

		fake := &fakeSubscriber{fn: func(int) (*paho.Suback, error) { return nil, errors.New("timeout") }}
		conn.connected(newSession(t.Context(), fake), true)

		defer conn.Subscribe("vin1", func([]Signal) {})()
		synctest.Wait()
		require.Equal(t, 1, fake.count())

		conn.mu.Lock()
		conn.disconnected()
		conn.mu.Unlock()

		time.Sleep(maxFirstRetry)
		synctest.Wait()
		assert.Equal(t, 1, fake.count(), "retried after disconnect")
	})
}

func TestPartialRejection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := testConnector(t)

		// ev rejected, status granted: final, not retried
		fake := &fakeSubscriber{fn: func(int) (*paho.Suback, error) {
			return &paho.Suback{Reasons: []byte{135, 1}}, errors.New("at least one requested subscription failed")
		}}
		conn.connected(newSession(t.Context(), fake), true)

		defer conn.Subscribe("vin1", func([]Signal) {})()
		synctest.Wait()
		require.Equal(t, 1, fake.count())

		time.Sleep(maxFirstRetry)
		synctest.Wait()
		assert.Equal(t, 1, fake.count())
	})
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
