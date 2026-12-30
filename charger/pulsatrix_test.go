package charger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pulsatrixServer counts accepted connections and publishes them until they are closed
func pulsatrixServer(t *testing.T) (string, *atomic.Int32, *atomic.Int32, chan *websocket.Conn) {
	var accepted, active atomic.Int32
	connC := make(chan *websocket.Conn, 10)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}

		accepted.Add(1)
		active.Add(1)
		defer active.Add(-1)
		connC <- conn

		for {
			if _, _, err := conn.Read(context.Background()); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)

	subject := sponsor.Subject
	sponsor.Subject = "test"
	t.Cleanup(func() { sponsor.Subject = subject })

	return strings.TrimPrefix(srv.URL, "http://"), &accepted, &active, connC
}

func TestPulsatrixStopsWithContext(t *testing.T) {
	host, accepted, active, _ := pulsatrixServer(t)

	ctx, cancel := context.WithCancel(t.Context())
	_, err := NewPulsatrix(ctx, host)
	require.NoError(t, err)

	cancel()
	require.Eventually(t, func() bool { return active.Load() == 0 }, 5*time.Second, 10*time.Millisecond)

	// longer than the reconnect delay
	time.Sleep(1500 * time.Millisecond)
	assert.Equal(t, int32(1), accepted.Load())
	assert.Equal(t, int32(0), active.Load())
}

func TestPulsatrixReconnectsOnce(t *testing.T) {
	host, accepted, active, connC := pulsatrixServer(t)

	wb, err := NewPulsatrix(t.Context(), host)
	require.NoError(t, err)

	// connection lost
	(<-connC).CloseNow()
	require.Eventually(t, func() bool { return accepted.Load() == 2 && active.Load() == 1 }, 5*time.Second, 10*time.Millisecond)

	// connection closed locally, as done after a failed write
	require.Eventually(t, func() bool { return wb.Enable(true) == nil }, time.Second, 10*time.Millisecond)
	wb.getConn().CloseNow()
	require.Error(t, wb.Enable(true))
	require.Eventually(t, func() bool { return accepted.Load() == 3 && active.Load() == 1 }, 5*time.Second, 10*time.Millisecond)

	// longer than the reconnect delay
	time.Sleep(1500 * time.Millisecond)
	assert.Equal(t, int32(3), accepted.Load())
	assert.Equal(t, int32(1), active.Load())
	require.NoError(t, wb.Enable(true))
}
