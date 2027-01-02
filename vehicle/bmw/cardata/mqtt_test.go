package cardata

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	pluginmqtt "github.com/evcc-io/evcc/plugin/mqtt"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/require"
)

func message(t *testing.T, vin string) []byte {
	t.Helper()

	b, err := json.Marshal(StreamingMessage{Vin: vin})
	require.NoError(t, err)

	return b
}

func recv(t *testing.T, ch <-chan StreamingMessage) StreamingMessage {
	t.Helper()

	select {
	case msg := <-ch:
		return msg
	case <-time.After(time.Second):
		t.Fatal("message not delivered")
		return StreamingMessage{}
	}
}

func TestMqttMultiSubscribe(t *testing.T) {
	conn := NewMqttConnector(context.TODO(), util.NewLogger("foo"), t.Name(), nil)

	// loadpoint and config page subscribing to the same vehicle, vin entered in mixed case
	ch1 := conn.Subscribe("wba12345")
	ch2 := conn.Subscribe("WBA12345")

	conn.handler("test", message(t, "WBA12345"))

	for _, ch := range []<-chan StreamingMessage{ch1, ch2} {
		require.Equal(t, "WBA12345", recv(t, ch).Vin)
	}

	// unsubscribing one subscriber must not steal the other's channel
	conn.Unsubscribe("WBA12345", ch1)
	conn.handler("test", message(t, "WBA12345"))

	_, ok := <-ch1
	require.False(t, ok, "ch1 not closed")
	require.Equal(t, "WBA12345", recv(t, ch2).Vin)

	conn.Unsubscribe("wba12345", ch2)
	require.Empty(t, conn.subscriptions)
}

func TestBrokerConnector(t *testing.T) {
	cc := pluginmqtt.Config{Broker: t.Name(), Password: "secret"}

	conn := NewBrokerConnector(context.TODO(), util.NewLogger("foo"), cc, "bmw/raw/+")
	require.Same(t, conn, NewBrokerConnector(context.TODO(), util.NewLogger("foo"), cc, "bmw/raw/+"), "connector not shared")

	other := cc
	other.Password = "other"
	require.NotSame(t, conn, NewBrokerConnector(context.TODO(), util.NewLogger("foo"), other, "bmw/raw/+"), "credentials share connector")

	// a bmw connector using the broker url as client id must not share the entry
	require.NotSame(t, conn, NewMqttConnector(context.TODO(), util.NewLogger("foo"), t.Name(), nil))

	ch := conn.Subscribe("wba12345")
	empty := conn.Subscribe("")

	for _, payload := range []string{
		"online",
		`{"status":"connected"}`,
		`{"vin":`,
		`{"vin":"WBA12345"}`,
	} {
		conn.brokerHandler(payload)
	}

	b, err := json.Marshal(StreamingMessage{Vin: "WBA12345", Data: map[string]StreamingData{"key": {Value: "1"}}})
	require.NoError(t, err)
	conn.brokerHandler(string(b))

	// invalid payloads are skipped, so the first message received is the valid one
	require.Equal(t, "WBA12345", recv(t, ch).Vin)

	conn.Unsubscribe("WBA12345", ch)
	conn.Unsubscribe("", empty)

	for _, c := range []<-chan StreamingMessage{ch, empty} {
		_, ok := <-c
		require.False(t, ok, "unexpected message")
	}
}

func TestMqttUnboundedQueue(t *testing.T) {
	conn := NewMqttConnector(context.TODO(), util.NewLogger("foo"), t.Name(), nil)

	ch := conn.Subscribe("WBA12345")

	// handler must not block on a receiver that is not reading
	for range 100 {
		conn.handler("test", message(t, "WBA12345"))
	}

	// queue is drained before the channel is closed
	conn.Unsubscribe("WBA12345", ch)

	var count int
	for range ch {
		count++
	}
	require.Equal(t, 100, count)
}

func TestConnectorReleasedWithLastUser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := util.NewLogger("foo")

		ctx1, cancel1 := context.WithCancel(t.Context())
		ctx2, cancel2 := context.WithCancel(t.Context())

		conn := NewMqttConnector(ctx1, log, t.Name(), nil)
		require.Same(t, conn, NewMqttConnector(ctx2, log, t.Name(), nil))

		cancel1()
		synctest.Wait()
		require.Same(t, conn, NewMqttConnector(ctx2, log, t.Name(), nil), "still in use")

		cancel2()
		synctest.Wait()
		require.NotSame(t, conn, NewMqttConnector(t.Context(), log, t.Name(), nil))
	})
}
