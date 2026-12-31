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

	ops := openapi2mcp.ExtractOpenAPIOperations(doc)

	byID := make(map[string]openapi2mcp.OpenAPIOperation)
	for _, op := range ops {
		byID[op.OperationID] = op
	}

	for _, opID := range []string{"updateSession", "deleteSession"} {
		schema := openapi2mcp.BuildInputSchema(byID[opID].Parameters, byID[opID].RequestBody)
		assert.NotContains(t, schema.Properties["id"].Description, "Loadpoint", opID)
	}

	for _, opID := range []string{"setLoadpointBatteryBoost", "setBatteryDischargeControl", "setBatteryGridDischarge", "setSolarAdjusted"} {
		schema := openapi2mcp.BuildInputSchema(byID[opID].Parameters, byID[opID].RequestBody)
		assert.NotContains(t, schema.Properties["enable"].Description, "Charging mode", opID)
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
