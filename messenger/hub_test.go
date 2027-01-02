package messenger

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/require"
)

type testMessenger chan string

func (m testMessenger) Send(title, msg string) { m <- msg }

// brokenVehicle is a vehicle without instance
type brokenVehicle struct{ vehicle.API }

func (brokenVehicle) ByName(string) (vehicle.API, error) { return brokenVehicle{}, nil }
func (brokenVehicle) Instance() api.Vehicle              { return nil }
func (brokenVehicle) GetLimitSoc() int                   { return 80 }
func (brokenVehicle) GetMinSoc() int                     { return 0 }
func (brokenVehicle) GetPlanSoc() (time.Time, int)       { return time.Time{}, 0 }

func TestApplyVehicleWithoutInstance(t *testing.T) {
	hub, err := NewHub(nil, brokenVehicle{})
	require.NoError(t, err)

	msg, err := hub.apply(Event{State: []util.Param{{Key: "vehicleName", Val: "db:1"}}}, "limit ${vehicleLimitSoc}")
	require.NoError(t, err)
	require.Equal(t, "limit 80", msg)
}

func TestHubFollowsRegistry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub, err := NewHub(globalconfig.MessagingEvents{"start": {Msg: "started"}}, nil)
		require.NoError(t, err)

		events := make(chan Event)
		go hub.Run(events)
		synctest.Wait()

		// added after the hub started
		sent := make(testMessenger, 1)
		dev := config.NewStaticDevice[api.Messenger](config.Named{Name: "test"}, sent)
		require.NoError(t, config.Messengers().Add(dev))

		events <- Event{Event: "start"}
		require.Equal(t, "started", <-sent)

		require.NoError(t, config.Messengers().Delete("test"))

		events <- Event{Event: "start"}
		close(events)
		synctest.Wait()

		require.Empty(t, sent)
	})
}
