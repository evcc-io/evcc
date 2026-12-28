package adax

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type server struct {
	logins, reads int
	valid         string // accepted token
	status        string // control status
	enabled       bool
}

func (s *server) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /auth/token", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "password", r.FormValue("grant_type"))

		w.Header().Set("Content-Type", "application/json")
		if r.FormValue("username") != "id" || r.FormValue("password") != "secret" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error": "invalid_grant"}`)
			return
		}

		s.logins++
		s.valid = fmt.Sprintf("token-%d", s.logins)
		fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer"}`, s.valid)
	})

	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+s.valid {
				fmt.Fprint(w, "null")
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("GET /rest/v1/content/", auth(func(w http.ResponseWriter, r *http.Request) {
		s.reads++
		fmt.Fprintf(w, `{"rooms":[{"id":1,"name":"Bath","heatingEnabled":%t,"targetTemperature":2150,"temperature":1987},{"id":2,"name":"Attic"}]}`, s.enabled)
	}))

	mux.HandleFunc("POST /rest/v1/control/", auth(func(w http.ResponseWriter, r *http.Request) {
		var req controlRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if s.status == "OK" {
			s.enabled = req.Rooms[0].HeatingEnabled
		}
		fmt.Fprintf(w, `{"rooms":[{"id":%d,"status":%q}]}`, req.Rooms[0].ID, s.status)
	}))

	return mux
}

func newTestAPI(t *testing.T, secret string) (*server, *API) {
	s := &server{status: "OK"}
	srv := httptest.NewServer(s.handler(t))
	t.Cleanup(srv.Close)
	return s, NewAPI(util.NewLogger("foo"), srv.URL, "id", secret)
}

func TestRoom(t *testing.T) {
	s, api := newTestAPI(t, "secret")

	room, err := api.Room(1)
	require.NoError(t, err)
	assert.Equal(t, int64(1987), *room.Temperature)
	assert.Equal(t, int64(2150), *room.TargetTemperature)
	assert.False(t, *room.HeatingEnabled)

	room, err = api.Room(2)
	require.NoError(t, err)
	assert.Nil(t, room.HeatingEnabled)
	assert.Nil(t, room.Temperature)

	_, err = api.Room(3)
	require.Error(t, err)

	assert.Equal(t, 1, s.logins)
	assert.Equal(t, 1, s.reads, "rooms must share a request")
}

func TestEnableHeating(t *testing.T) {
	s, api := newTestAPI(t, "secret")

	_, err := api.Room(1)
	require.NoError(t, err)

	require.NoError(t, api.EnableHeating(1, true))

	room, err := api.Room(1)
	require.NoError(t, err)
	assert.True(t, *room.HeatingEnabled, "control must invalidate the cache")

	s.status = "NoAccess"
	require.ErrorContains(t, api.EnableHeating(1, false), "NoAccess")
}

func TestRejectedToken(t *testing.T) {
	s, api := newTestAPI(t, "secret")

	require.NoError(t, api.EnableHeating(1, true))
	s.valid = "revoked"
	require.NoError(t, api.EnableHeating(1, false))

	assert.Equal(t, 2, s.logins)
	assert.False(t, s.enabled)
}

func TestInvalidCredentials(t *testing.T) {
	_, api := newTestAPI(t, "wrong")

	_, err := api.Rooms()
	require.ErrorContains(t, err, "login")
}
