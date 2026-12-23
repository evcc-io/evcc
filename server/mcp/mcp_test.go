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
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)

	_, err := requestHandler(util.NewLogger("test"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	}))(req)
	require.Error(t, err)

	// other panics are not swallowed
	assert.PanicsWithValue(t, "boom", func() {
		_, _ = requestHandler(util.NewLogger("test"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic("boom")
		}))(req)
	})
}
