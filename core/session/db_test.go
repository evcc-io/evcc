package session

import (
	"testing"

	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigrateSolarPercentage(t *testing.T) {
	for _, tc := range []struct {
		title  string
		schema string
		rows   string
	}{
		{
			"solar percentage only",
			"`id` integer PRIMARY KEY, `charged_kwh` real, `solar_percentage` real",
			"(1, 10, 75), (2, 10, NULL)",
		},
		{
			// older version run after the migration: it adds solar_percentage again and fills it for its own sessions
			"older version in between",
			"`id` integer PRIMARY KEY, `charged_kwh` real, `solar_percentage` real, `autarky` real, `pv_share` real",
			"(1, 10, NULL, 0.75, 0.5), (2, 10, NULL, NULL, NULL), (3, 10, 40, NULL, NULL)",
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			database, err := db.New("sqlite", ":memory:")
			require.NoError(t, err)
			require.NoError(t, database.Exec("CREATE TABLE `sessions` ("+tc.schema+")").Error)
			require.NoError(t, database.Exec("INSERT INTO `sessions` VALUES "+tc.rows).Error)

			_, err = NewStore("foo", database)
			require.NoError(t, err)

			assert.False(t, database.Migrator().HasColumn(new(Session), "solar_percentage"))

			var res Sessions
			require.NoError(t, database.Order("id").Find(&res).Error)

			assert.Equal(t, new(0.75), res[0].Autarky)
			assert.Nil(t, res[1].Autarky)
			assert.Nil(t, res[1].PvShare)
			assert.Nil(t, res[1].BatteryShare)

			if len(res) > 2 {
				assert.Equal(t, new(0.5), res[0].PvShare)
				assert.Equal(t, new(0.4), res[2].Autarky)
			}

			// idempotent
			_, err = NewStore("foo", database)
			require.NoError(t, err)
		})
	}
}
