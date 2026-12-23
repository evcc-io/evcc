package meter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/require"
)

func TestMaxACPowerRetry(t *testing.T) {
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reads.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("800"))
	}))
	defer srv.Close()

	var cc pvMaxACPowerCtx
	require.NoError(t, util.DecodeOther(map[string]any{
		"maxacpower": map[string]any{"source": "http", "uri": srv.URL},
	}, &cc))

	// unavailable at startup must not drop the rating for good
	g := cc.Decorator(context.TODO())
	require.NotNil(t, g)

	for range 2 {
		require.Equal(t, 800.0, g())
	}
	require.EqualValues(t, 2, reads.Load(), "kept after first valid reading")
}

func TestMaxACPowerStatic(t *testing.T) {
	require.Nil(t, (&pvMaxACPowerCtx{}).Decorator(context.TODO()))
	require.Equal(t, 600.0, (&pvMaxACPowerCtx{MaxACPower: 600}).Decorator(context.TODO())())
}
