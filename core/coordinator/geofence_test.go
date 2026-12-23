package coordinator

import (
	"errors"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type positionedVehicle struct {
	*api.MockVehicle
	*api.MockChargeState
	lat, lon float64
	err      error
}

func (v *positionedVehicle) Position() (float64, float64, error) {
	return v.lat, v.lon, v.err
}

func TestDistance(t *testing.T) {
	// one degree of latitude
	assert.InDelta(t, 111195, distance(types.Location{}, types.Location{Lat: 1}), 1)
	// one degree of longitude at the equator
	assert.InDelta(t, 111195, distance(types.Location{}, types.Location{Lon: 1}), 1)
	assert.Zero(t, distance(types.Location{Lat: 52.5, Lon: 13.4}, types.Location{Lat: 52.5, Lon: 13.4}))
}

func TestVehicleDetectByStatusAway(t *testing.T) {
	site := types.Location{Lat: 52.5156, Lon: 13.3801}
	near := types.Location{Lat: 52.5160, Lon: 13.3801} // 44m
	far := types.Location{Lat: 52.5256, Lon: 13.3801}  // 1.1km

	for _, tc := range []struct {
		name   string
		site   *types.Location
		v1, v2 types.Location
		v2err  error
		match  int // 0: none
	}{
		{"no site location", nil, near, far, nil, 0},
		{"second away", &site, near, far, nil, 1},
		{"first away", &site, far, near, nil, 2},
		{"both near", &site, near, near, nil, 0},
		{"both away", &site, far, far, nil, 0},
		{"no fix", &site, near, types.Location{}, nil, 0},
		{"position error", &site, near, far, errors.New("foo"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			t.Cleanup(func() { require.NoError(t, settings.Delete(keys.Location)) })
			if tc.site != nil {
				require.NoError(t, settings.SetJson(keys.Location, tc.site))
			}

			vehicle := func(loc types.Location, err error) *positionedVehicle {
				v := &positionedVehicle{api.NewMockVehicle(ctrl), api.NewMockChargeState(ctrl), loc.Lat, loc.Lon, err}
				v.MockVehicle.EXPECT().GetTitle().Return("foo").AnyTimes()
				v.MockChargeState.EXPECT().Status().Return(api.StatusB, nil)
				return v
			}

			vehicles := []api.Vehicle{vehicle(tc.v1, nil), vehicle(tc.v2, tc.v2err)}
			c := New(util.NewLogger("foo"), vehicles)

			var expect api.Vehicle
			if tc.match > 0 {
				expect = vehicles[tc.match-1]
			}

			assert.Equal(t, expect, c.identifyVehicleByStatus(vehicles, api.StatusB))
		})
	}
}
