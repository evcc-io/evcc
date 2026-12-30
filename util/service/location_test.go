package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocation(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	t.Cleanup(func() { require.NoError(t, settings.Delete(keys.Location)) })

	get := func(h http.HandlerFunc) string {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec.Body.String()
	}

	// no suggestion without site location
	assert.JSONEq(t, `[]`, get(getLatitude))
	assert.JSONEq(t, `[]`, get(getLongitude))

	require.NoError(t, settings.SetJson(keys.Location, types.Location{Lat: 52.5, Lon: 13.4}))
	assert.JSONEq(t, `["52.5"]`, get(getLatitude))
	assert.JSONEq(t, `["13.4"]`, get(getLongitude))
}
