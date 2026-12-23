package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestHandlerAbort(t *testing.T) {
	serve := func(v any) error {
		_, err := requestHandler(util.NewLogger("test"), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(v)
		}))(httptest.NewRequest(http.MethodGet, "/api/state", nil))
		return err
	}

	require.Error(t, serve(http.ErrAbortHandler))

	// other panics are not swallowed
	assert.PanicsWithValue(t, "boom", func() { _ = serve("boom") })
}
