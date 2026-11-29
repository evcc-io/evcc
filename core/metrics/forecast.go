package metrics

import (
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
)

// forecast is a snapshot of the solar forecast, taken in the first slot it shows up in.
// Keyed like meters, so a snapshot joins the forecast entity's slot it was taken in.
type forecast struct {
	Meter   int    `gorm:"column:meter;primaryKey;autoIncrement:false"`
	Ts      int64  `gorm:"column:ts;primaryKey;autoIncrement:false"` // start of 15min slot
	Entity  entity `gorm:"foreignkey:Meter;references:Id"`
	Created int64  `gorm:"column:created"` // capture time
	Solar   string `gorm:"column:solar"`   // [[ts, W], ...] as published to the UI
}

// PersistForecast stores the solar forecast unless it equals the latest snapshot.
// A later change within the same slot is stored with the next slot.
func (c *Collector) PersistForecast(solar []byte) error {
	now := c.accu.clock.Now()

	return db.Instance.Exec(`INSERT OR IGNORE INTO forecasts (meter, ts, created, solar)
		SELECT @meter, @ts, @created, @solar
		WHERE @solar IS NOT (SELECT solar FROM forecasts WHERE meter = @meter ORDER BY ts DESC LIMIT 1)`,
		map[string]any{
			"meter":   c.entity.Id,
			"ts":      now.Truncate(tariff.SlotDuration).Unix(),
			"created": now.Unix(),
			"solar":   string(solar),
		},
	).Error
}
