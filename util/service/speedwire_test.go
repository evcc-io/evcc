package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSpeedwireReadInvalid(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"missing uri", "value=BatteryCapacity"},
		{"missing value", "uri=127.0.0.1"},
		{"unknown value", "uri=127.0.0.1&value=foo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			speedwireRead(w, httptest.NewRequest(http.MethodGet, "/read?"+tc.query, nil))

			assert.Equal(t, http.StatusBadRequest, w.Code)
		})
	}
}
