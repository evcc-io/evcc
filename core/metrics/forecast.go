package metrics

import (
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"gorm.io/gorm"
)

// forecast is a snapshot of the solar forecast, taken whenever it changes.
// The first forecast of a slot is the earliest snapshot covering it.
type forecast struct {
	Timestamp int64  `gorm:"column:ts;primaryKey;autoIncrement:false"` // capture time, aliases the rowid so no index is needed
	Slot      int64  `gorm:"column:slot"`                              // start of the slot the snapshot was taken in
	Solar     string `gorm:"column:solar"`                             // [[ts, W], ...] as published to the UI
}

func (forecast) TableName() string {
	return "forecasts"
}

func init() {
	db.Register(func(_ *gorm.DB) error {
		return db.Instance.AutoMigrate(new(forecast))
	})
}

// PersistForecast stores the solar forecast unless it equals the latest snapshot.
func PersistForecast(ts time.Time, solar []byte) error {
	return db.Instance.Exec(`INSERT OR IGNORE INTO forecasts (ts, slot, solar)
		SELECT @ts, @slot, @solar WHERE @solar IS NOT (SELECT solar FROM forecasts ORDER BY ts DESC LIMIT 1)`,
		map[string]any{"ts": ts.Unix(), "slot": ts.Truncate(tariff.SlotDuration).Unix(), "solar": string(solar)},
	).Error
}

// deleteForecasts removes the snapshots taken in [from,to) along with the forecast entity's slots
func deleteForecasts(tx *gorm.DB, from, to time.Time, filter []EnergyFilter) error {
	if len(filter) > 0 {
		if sub := entityQuery(filter[0]); sub != nil {
			var n int64
			if err := tx.Model(new(entity)).Where(`id IN (?) AND "group" = ?`, sub, Forecast).Count(&n).Error; err != nil || n == 0 {
				return err
			}
		}
	}
	return tx.Where("ts >= ? AND ts < ?", from.Unix(), to.Unix()).Delete(new(forecast)).Error
}
