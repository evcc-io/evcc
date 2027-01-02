package cmd

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/core"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestConfigureLoadpointsStalePhases asserts that a stored automatic phase mode
// no longer supported by the charger does not fail boot
func TestConfigureLoadpointsStalePhases(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	// charger without phase switching
	var charger api.Charger = api.NewMockCharger(gomock.NewController(t))
	require.NoError(t, config.Chargers().Add(config.NewStaticDevice(config.Named{Name: "test"}, charger)))

	conf, err := config.AddConfig(templates.Loadpoint, map[string]any{"charger": "test", "phasesConfigured": 0})
	require.NoError(t, err)
	t.Cleanup(func() { _ = config.Loadpoints().Delete(config.NameForID(conf.ID)) })

	require.NoError(t, configureLoadpoints(globalconfig.All{}))

	lp := config.Loadpoints().Devices()[0].Instance()
	require.Equal(t, 3, lp.GetPhasesConfigured())
}

func TestConfigureLoadpointsDeleteEndsContext(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()
	t.Cleanup(config.Reset)

	charger := api.NewMockCharger(gomock.NewController(t))
	charger.EXPECT().Enabled().Return(false, nil)
	require.NoError(t, config.Chargers().Add(config.NewStaticDevice(config.Named{Name: "test"}, api.Charger(charger))))

	_, err := config.AddConfig(templates.Loadpoint, map[string]any{"charger": "test"})
	require.NoError(t, err)
	require.NoError(t, configureLoadpoints(globalconfig.All{}))

	dev := config.Loadpoints().Devices()[0].(config.ConfigurableDevice[loadpoint.API])
	require.NoError(t, dev.Delete())

	// nobody receives, publishing blocks unless the context has ended
	dev.Instance().(*core.Loadpoint).Prepare(new(core.Site), make(chan util.Param), nil, nil)
}

// a loadpoint with invalid config keeps its position, later loadpoints keep their index
func TestConfigureLoadpointsInvalidConfig(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	var charger api.Charger = api.NewMockCharger(gomock.NewController(t))
	require.NoError(t, config.Chargers().Add(config.NewStaticDevice(config.Named{Name: "test"}, charger)))

	_, err := config.AddConfig(templates.Loadpoint, map[string]any{"charger": "test", "priority": "abc"})
	require.NoError(t, err)
	_, err = config.AddConfig(templates.Loadpoint, map[string]any{"charger": "test"})
	require.NoError(t, err)

	require.Error(t, configureLoadpoints(globalconfig.All{}))

	devs := config.Loadpoints().Devices()
	require.Len(t, devs, 2)
	require.Nil(t, devs[0].Instance())
	require.NotNil(t, devs[1].Instance())
}
