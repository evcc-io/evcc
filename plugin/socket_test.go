package plugin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestSockePlugin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second*10)
	defer cancel()

	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		require.NoError(t, err)
		defer c.Close(websocket.StatusNormalClosure, "")

		uuids := []string{"foo", "bar"}
		for i := 0; ; i++ {
			json := fmt.Sprintf(`{"data":{"uuid":"%s","tuples":[[1682319567986,%d]]}}`, uuids[i%2], i%2)

			if err := c.Write(ctx, websocket.MessageText, []byte(json)); err != nil {
				require.NoError(t, err)
			}

			select {
			case <-time.Tick(time.Millisecond):
			case <-ctx.Done():
				return
			}
		}
	}))
	srv.Start()

	addr := "ws://" + srv.Listener.Addr().String()
	p, err := NewSocketPluginFromConfig(t.Context(), map[string]any{
		"uri": addr,
		"jq":  `.data | select(.uuid=="bar") .tuples[0][1]`,
	})
	require.NoError(t, err)

	<-p.(*Socket).val.Done()

	g, err := p.(IntGetter).IntGetter()
	require.NoError(t, err)

	i, err := g()
	require.NoError(t, err)
	require.Equal(t, int64(1), i)
}

func TestSocketPluginStopsWithContext(t *testing.T) {
	closed := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}

		cancel()
		_, _, _ = c.Read(context.Background())
		close(closed) // panics on reconnect
	}))
	t.Cleanup(srv.Close)

	_, err := NewSocketPluginFromConfig(ctx, map[string]any{
		"uri":     "ws://" + srv.Listener.Addr().String(),
		"timeout": time.Minute,
	})
	require.ErrorIs(t, err, context.Canceled)

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("connection still open")
	}
}
