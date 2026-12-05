package charger

import (
	"io"
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nexblueTransport struct {
	status int
	body   string
	cmds   []string
}

func (t *nexblueTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var b []byte
	if req.Body != nil {
		b, _ = io.ReadAll(req.Body)
	}
	t.cmds = append(t.cmds, path.Base(req.URL.Path)+string(b))

	return &http.Response{
		StatusCode: t.status,
		Body:       io.NopCloser(strings.NewReader(t.body)),
		Request:    req,
	}, nil
}

func TestNexblueCurrentLimit(t *testing.T) {
	log := util.NewLogger("foo")
	tr := &nexblueTransport{status: http.StatusOK, body: `{"result":0}`}

	var status nexblueStatus
	wb := &Nexblue{
		Helper:  request.NewHelper(log),
		log:     log,
		statusG: util.ResettableCached(func() (nexblueStatus, error) { return status, nil }, 0),
	}
	wb.Client.Transport = tr

	// firmware without dynamic current limit
	require.NoError(t, wb.MaxCurrent(8))
	assert.Equal(t, []string{`set_current_limit{"current_limit":8}`}, tr.cmds)

	// deferred until the session is active
	tr.cmds = nil
	status = nexblueStatus{ChargingState: 1, DynamicCurrentLimit: new(float64)}
	require.NoError(t, wb.MaxCurrentMillis(6.34))
	assert.Empty(t, tr.cmds)

	status.ChargingState = 2
	res, err := wb.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusC, res)
	assert.Equal(t, []string{`set_dynamic_current_limit{"current_limit":6.3}`}, tr.cmds)

	// unchanged current is not sent again
	require.NoError(t, wb.MaxCurrentMillis(6.3))
	_, err = wb.Status()
	require.NoError(t, err)
	assert.Len(t, tr.cmds, 1)

	tr.body = `{"result":3}`
	assert.EqualError(t, wb.MaxCurrent(10), "set_dynamic_current_limit: RCD check failed (3)")

	tr.status, tr.body = http.StatusBadRequest, `{"code":3006,"message":"request throttled, please try again later"}`
	assert.EqualError(t, wb.Enable(false), "stop_charging: request throttled, please try again later (3006)")
}
