package metrics

import (
	"time"

	"github.com/evcc-io/evcc/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// forecastFirst is the earliest solar forecast seen for a slot. The forecast
// entity's meter rows hold the latest one, the slot it was made for joins the two.
type forecastFirst struct {
	Timestamp int64 `gorm:"column:ts;primaryKey;autoIncrement:false"` // 15min boundary, aliases the rowid so no index is needed
	Energy    int64 `gorm:"column:energy"`                            // Wh, whole numbers store in 1-3 bytes
}

func (forecastFirst) TableName() string {
	return "forecast_first"
}

func init() {
	db.Register(func(_ *gorm.DB) error {
		return db.Instance.AutoMigrate(new(forecastFirst))
	})
}

// PersistFirstForecast stores the slot energies in Wh, keyed by slot start.
// Slots stored before keep their value.
func PersistFirstForecast(energy map[time.Time]float64) error {
	rows := make([]forecastFirst, 0, len(energy))
	for ts, e := range energy {
		rows = append(rows, forecastFirst{Timestamp: ts.Unix(), Energy: int64(e + 0.5)})
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Instance.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// deleteFirstForecast removes the first forecasts in [from,to) along with the
// forecast entity's slots they belong to
func deleteFirstForecast(tx *gorm.DB, from, to time.Time, filter []EnergyFilter) error {
	if len(filter) > 0 {
		for _, v := range []string{filter[0].Group, filter[0].Name, filter[0].Title} {
			if v != "" && v != Forecast {
				return nil
			}
		}
	}
	return tx.Where("ts >= ? AND ts < ?", from.Unix(), to.Unix()).Delete(new(forecastFirst)).Error
}
