package core

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/require"
)

func TestStatsCalculate(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, db.Instance.AutoMigrate(new(session.Session)))

	autarky := 0.5
	for energy, finished := range map[float64]time.Time{
		// 02:00 utc, sorts after the bound as text
		1: time.Date(2026, 1, 1, 3, 0, 0, 0, time.FixedZone("", 3600)),
		2: time.Date(2026, 1, 1, 5, 30, 0, 0, time.UTC),
		// never finished
		4: {},
	} {
		require.NoError(t, db.Instance.Create(&session.Session{
			Finished:      finished,
			ChargedEnergy: energy,
			Autarky:       &autarky,
		}).Error)
	}

	// 05:00 utc
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", -5*3600))

	stats := NewStats()
	require.Equal(t, 2.0, stats.calculate(from)["chargedKWh"])
	require.Equal(t, 7.0, stats.calculate(time.Time{})["chargedKWh"])
	require.Equal(t, 0.5, stats.calculate(time.Time{})["autarky"])
}
