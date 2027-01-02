package charger

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLektricoStatusReason(t *testing.T) {
	for _, tc := range []struct {
		state   string
		current int
		limit   int
		reason  api.Reason
	}{
		{"B_AUTH", 16, 0, api.ReasonWaitingForAuthorization},
		{"B", 16, 9, api.ReasonWaitingForCharger},
		{"B", 0, 9, api.ReasonUnknown}, // paused by evcc
		{"B", 16, 8, api.ReasonUnknown},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"charger_state":"B","extended_charger_state":%q,"dynamic_current":%d,"current_limit_reason":%d}`, tc.state, tc.current, tc.limit)
		}))
		defer srv.Close()

		wb, err := NewLektrico(srv.Listener.Addr().String(), time.Second)
		require.NoError(t, err)

		reason, err := wb.StatusReason()
		require.NoError(t, err)
		assert.Equal(t, tc.reason, reason, "%+v", tc)
	}
}
