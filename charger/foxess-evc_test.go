package charger

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFoxESSEVCStatusReason(t *testing.T) {
	for _, tc := range []struct {
		status  uint16
		enabled bool
		reason  api.Reason
	}{
		{foxStatusConnect, false, api.ReasonWaitingForAuthorization},
		{foxStatusSwitching, true, api.ReasonWaitingForCharger},
		{foxStatusSwitching, false, api.ReasonUnknown},
		{foxStatusPause, true, api.ReasonUnknown},
	} {
		wb := &FoxESSEVC{status: tc.status, enabled: tc.enabled}

		reason, err := wb.StatusReason()
		require.NoError(t, err)
		assert.Equal(t, tc.reason, reason, "%+v", tc)
	}
}
