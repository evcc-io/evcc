package tasmota

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSMLGroup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"StatusSNS":{"Time":"2026-12-22T10:00:00","SML":{"Total_in":22866.3946,"Total_out":23551.0109,"Power_curr":779},"Haus":{"Total_in":5549.0105,"Power_curr":-148},"TempUnit":"C"}}`)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		sml           string
		power, energy float64
	}{
		{"", 779, 22866.3946},
		{DefaultSML, 779, 22866.3946},
		{"Haus", -148, 5549.0105},
	} {
		t.Run(tc.sml, func(t *testing.T) {
			conn, err := NewConnection(srv.URL, "", "", tc.sml, []int{1}, 0)
			require.NoError(t, err)

			power, err := conn.CurrentPower()
			require.NoError(t, err)
			assert.Equal(t, tc.power, power)

			energy, err := conn.TotalEnergy()
			require.NoError(t, err)
			assert.Equal(t, tc.energy, energy)
		})
	}

	// must not leak readings from the SML group
	conn, err := NewConnection(srv.URL, "", "", "Haus", []int{1}, 0)
	require.NoError(t, err)
	_, err = conn.ReturnEnergy()
	require.Error(t, err)

	conn, err = NewConnection(srv.URL, "", "", "missing", []int{1}, 0)
	require.NoError(t, err)
	_, err = conn.CurrentPower()
	require.ErrorContains(t, err, "missing sml group")
}

// plugs have no SML group, both as charger (empty name) and as meter (default name)
func TestPlugWithoutSML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"StatusSNS":{"ENERGY":{"Total":1290.396,"Power":47.11}}}`)
	}))
	defer srv.Close()

	for _, sml := range []string{"", DefaultSML} {
		t.Run(sml, func(t *testing.T) {
			conn, err := NewConnection(srv.URL, "", "", sml, []int{1}, 0)
			require.NoError(t, err)

			power, err := conn.CurrentPower()
			require.NoError(t, err)
			assert.Equal(t, 47.11, power)

			energy, err := conn.TotalEnergy()
			require.NoError(t, err)
			assert.Equal(t, 1290.396, energy)
		})
	}
}
