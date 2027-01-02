package coordinator

import (
	"slices"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func TestVehicleDetectByStatus(t *testing.T) {
	ctrl := gomock.NewController(t)

	type vehicle struct {
		*api.MockVehicle
		*api.MockChargeState
	}

	v1 := &vehicle{api.NewMockVehicle(ctrl), api.NewMockChargeState(ctrl)}
	v2 := &vehicle{api.NewMockVehicle(ctrl), api.NewMockChargeState(ctrl)}

	type testcase struct {
		string
		v1, v2 api.ChargeStatus
		res    api.Vehicle
	}
	tc := []testcase{
		{"A/A->0", api.StatusA, api.StatusA, nil},
		{"B/A->1", api.StatusB, api.StatusA, v1},
		{"B/A->1", api.StatusB, api.StatusA, v1},
		{"A/B->2", api.StatusA, api.StatusB, v2},
		{"A/B->2", api.StatusA, api.StatusB, v2},
		{"A/C->2", api.StatusA, api.StatusC, v2},
		{"A/C->2", api.StatusA, api.StatusC, v2},
		{"B/B->1", api.StatusB, api.StatusB, nil},
		{"B/C->1", api.StatusB, api.StatusC, v1},
		{"B/C->1", api.StatusB, api.StatusC, v1},
		{"C/B->2", api.StatusC, api.StatusB, v2},
		{"C/B->2", api.StatusC, api.StatusB, v2},
		{"C/C->1", api.StatusC, api.StatusC, nil},
	}

	log := util.NewLogger("foo")
	vehicles := []api.Vehicle{v1, v2}

	v1.MockVehicle.EXPECT().GetTitle().Return("v1").AnyTimes()
	v2.MockVehicle.EXPECT().GetTitle().Return("v2").AnyTimes()
	v1.MockVehicle.EXPECT().Identifiers().Return(nil).AnyTimes()
	v2.MockVehicle.EXPECT().Identifiers().Return([]string{"it's me"}).AnyTimes()
	v1.MockVehicle.EXPECT().Features().Return(nil).AnyTimes()
	v2.MockVehicle.EXPECT().Features().Return(nil).AnyTimes()

	var lp loadpoint.API
	c := New(log, vehicles)

	for _, tc := range tc {
		t.Logf("%+v", tc)

		v1.MockChargeState.EXPECT().Status().Return(tc.v1, nil)
		v2.MockChargeState.EXPECT().Status().Return(tc.v2, nil)

		available := c.availableDetectibleVehicles(lp) // include id-able vehicles
		res := c.identifyVehicleByStatus(available, api.StatusB)
		if tc.res != res {
			t.Errorf("expected %v, got %v", tc.res, res)
		}

		if res != nil {
			c.acquire(lp, res)
		} else {
			c.release(res)
		}
	}
}

func TestReplace(t *testing.T) {
	ctrl := gomock.NewController(t)

	v1, v2, v3 := api.NewMockVehicle(ctrl), api.NewMockVehicle(ctrl), api.NewMockVehicle(ctrl)
	lp := loadpoint.NewMockAPI(ctrl)

	c := New(util.NewLogger("foo"), []api.Vehicle{v1, v2})
	c.acquire(lp, v1)

	// owner takes over the new instance
	lp.EXPECT().SetVehicle(v3).Do(func(v api.Vehicle) {
		c.acquire(lp, v)
	})
	c.Replace(v1, v3)

	assert.True(t, slices.Equal([]api.Vehicle{v3, v2}, c.GetVehicles(false)))
	assert.Nil(t, c.Owner(v1))
	assert.Same(t, lp, c.Owner(v3))

	// missing old instance adds the vehicle
	c.Replace(nil, v1)
	assert.True(t, slices.Equal([]api.Vehicle{v3, v2, v1}, c.GetVehicles(false)))

	// missing new instance removes the vehicle and releases the owner
	lp.EXPECT().SetVehicle(nil)
	c.Replace(v3, nil)

	assert.True(t, slices.Equal([]api.Vehicle{v2, v1}, c.GetVehicles(false)))
	assert.Nil(t, c.Owner(v3))
}
