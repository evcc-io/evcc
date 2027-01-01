package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/evcc-io/evcc/util"
	openapi2mcp "github.com/evcc-io/openapi-mcp"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestToolParameterDescriptions ensures MCP tool schemas reuse shared OpenAPI parameters
// only where their description also fits the operation
func TestToolParameterDescriptions(t *testing.T) {
	var doc *openapi3.T
	require.NoError(t, json.Unmarshal(spec, &doc))
	require.NoError(t, openapi3.NewLoader().ResolveRefsIn(doc, nil))

	byID := make(map[string]openapi2mcp.OpenAPIOperation)
	for _, op := range openapi2mcp.ExtractOpenAPIOperations(doc) {
		byID[op.OperationID] = op
	}

	tc := []struct {
		operationID string
		param       string
		description string
	}{
		{"updateSession", "id", "Session id, as returned by GET /sessions"},
		{"deleteSession", "id", "Session id, as returned by GET /sessions"},
		{"setLoadpointBatteryBoost", "enable", "Enable (true) or disable (false)."},
		{"setBatteryDischargeControl", "enable", "Enable (true) or disable (false)."},
		{"setBatteryGridDischarge", "enable", "Enable (true) or disable (false)."},
		{"setSolarAdjusted", "enable", "Enable (true) or disable (false)."},
	}

	for _, tc := range tc {
		t.Run(tc.operationID, func(t *testing.T) {
			schema := openapi2mcp.BuildInputSchema(byID[tc.operationID].Parameters, byID[tc.operationID].RequestBody)
			assert.Equal(t, tc.description, schema.Properties[tc.param].Description)
		})
	}
}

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
