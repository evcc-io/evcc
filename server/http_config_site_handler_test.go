package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateTimezone(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	t.Cleanup(func() { _ = settings.Delete(keys.Timezone) })

	local := time.Local

	published := map[string]any{}
	handler := updateTimezoneHandler(func(key string, val any) { published[key] = val })

	for _, tc := range []struct {
		body string
		code int
		want string
	}{
		{`"Not/AZone"`, http.StatusBadRequest, ""},
		{`"Local"`, http.StatusBadRequest, ""},
		{`"../etc/passwd"`, http.StatusBadRequest, ""},
		{`"./Europe/Berlin"`, http.StatusBadRequest, ""},
		{`42`, http.StatusBadRequest, ""},
		{`"America/Santiago"`, http.StatusOK, "America/Santiago"},
		{`""`, http.StatusOK, ""},
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(tc.body)))

		assert.Equal(t, tc.code, rec.Code, tc.body)

		saved, _ := settings.String(keys.Timezone)
		assert.Equal(t, tc.want, saved, tc.body)
	}

	// the saved value is published, the running time zone applies on restart only
	assert.Equal(t, map[string]any{keys.TimezoneConfigured: ""}, published)
	assert.Same(t, local, time.Local)
}
