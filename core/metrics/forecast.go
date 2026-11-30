package metrics

import (
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"gorm.io/gorm/clause"
)

// forecast is a snapshot of the solar forecast, taken in the first slot it shows up in.
// Keyed like meters, so a snapshot joins the forecast entity's slot it was taken in.
type forecast struct {
	Meter  int    `gorm:"column:meter;primaryKey;autoIncrement:false"`
	Ts     int64  `gorm:"column:ts;primaryKey;autoIncrement:false"` // start of 15min slot
	Entity entity `gorm:"foreignkey:Meter;references:Id"`
	Solar  string `gorm:"column:solar"` // [[ts, W], ...] as published to the UI
}

// PersistForecast stores the solar forecast unless it equals the latest snapshot and
// reports whether the latest snapshot now holds it. A change within the slot of the
// latest snapshot is not stored, the caller retries with the next slot.
func (c *Collector) PersistForecast(solar []byte) (bool, error) {
	var latest string
	if err := db.Instance.Raw(`SELECT solar FROM forecasts WHERE meter = ? ORDER BY ts DESC LIMIT 1`, c.entity.Id).Scan(&latest).Error; err != nil {
		return false, err
	}
	if latest == string(solar) {
		return true, nil
	}

	res := db.Instance.Clauses(clause.OnConflict{DoNothing: true}).Create(&forecast{
		Meter: c.entity.Id,
		Ts:    c.accu.clock.Now().Truncate(tariff.SlotDuration).Unix(),
		Solar: string(solar),
	})
	return res.RowsAffected > 0, res.Error
}
