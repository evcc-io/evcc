package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/require"
)

func TestSessionHandlerFilter(t *testing.T) {
	local := time.Local
	t.Cleanup(func() { time.Local = local })

	var err error
	time.Local, err = time.LoadLocation("Pacific/Auckland")
	require.NoError(t, err)

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, db.Instance.AutoMigrate(new(session.Session)))

	for _, ts := range []time.Time{
		time.Date(2026, 4, 30, 23, 59, 0, 0, time.Local),
		time.Date(2026, 5, 1, 0, 1, 0, 0, time.Local),
		// local May 1 00:30, stored with another offset
		time.Date(2026, 4, 30, 12, 30, 0, 0, time.UTC),
		time.Date(2026, 5, 31, 23, 59, 0, 0, time.Local),
		// after daylight saving started on september 27
		time.Date(2026, 9, 30, 23, 59, 0, 0, time.Local),
		time.Date(2026, 6, 1, 0, 1, 0, 0, time.Local),
		time.Date(2027, 1, 1, 0, 1, 0, 0, time.Local),
	} {
		require.NoError(t, db.Instance.Create(&session.Session{
			Created:       ts,
			Finished:      ts.Add(time.Hour),
			ChargedEnergy: 1.0,
		}).Error)
	}

	for _, tc := range []struct {
		query string
		code  int
		count int
	}{
		{"", http.StatusOK, 7},
		{"year=2026", http.StatusOK, 6},
		{"year=2026&month=9", http.StatusOK, 1},
		{"year=2026&month=10", http.StatusOK, 0},
		{"year=2026&month=5", http.StatusOK, 3},
		{"year=2026&month=05", http.StatusOK, 3},
		{"year=2026&month=6", http.StatusOK, 1},
		{"year=2026&month=0", http.StatusBadRequest, 0},
		{"month=5", http.StatusBadRequest, 0},
		{"year=2026&month=13", http.StatusBadRequest, 0},
		{"year=abc", http.StatusBadRequest, 0},
		{"year=2000", http.StatusBadRequest, 0},
		{"year=2026&month=abc", http.StatusBadRequest, 0},
	} {
		rec := httptest.NewRecorder()
		sessionHandler(rec, httptest.NewRequest(http.MethodGet, "/?"+tc.query, nil))
		require.Equal(t, tc.code, rec.Code, tc.query)

		if tc.code != http.StatusOK {
			continue
		}

		var got session.Sessions
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Len(t, got, tc.count, tc.query)
	}
}
