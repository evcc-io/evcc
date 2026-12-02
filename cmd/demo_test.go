package cmd

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedDemoHistory(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	now := time.Date(2026, time.December, 10, 17, 0, 0, 0, time.UTC)
	require.NoError(t, seedDemoHistory(now))

	var sessions int64
	require.NoError(t, db.Instance.Model(&session.Session{}).Count(&sessions).Error)
	assert.Positive(t, sessions)

	flow, err := metrics.QueryFlow(now.Add(-24*time.Hour), now)
	require.NoError(t, err)
	assert.NotEmpty(t, flow.Flows)

	batteries, err := metrics.QueryEnergy(now.Add(-24*time.Hour), now, "15m", false, metrics.EnergyFilter{Group: metrics.Battery})
	require.NoError(t, err)
	require.Len(t, batteries, 1)
	require.NotEmpty(t, batteries[0].Data)
	assert.NotNil(t, batteries[0].Data[0].SocTemp)
}
