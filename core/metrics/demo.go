package metrics

import (
	"math"
	"time"

	"github.com/evcc-io/evcc/tariff"
	"gorm.io/gorm"
)

// SeedDemoHistory adds synthetic meter history if the transaction has none.
func SeedDemoHistory(tx *gorm.DB, now time.Time) (bool, error) {
	var count int64
	if err := tx.Model(&meter{}).Count(&count).Error; err != nil || count != 0 {
		return false, err
	}

	devices := []entity{
		{Group: PV, Name: "pv", Title: "pv"},
		{Group: Home, Name: Home, Title: Home},
		{Group: Grid, Name: "grid", Title: Grid},
		{Group: Battery, Name: "battery", Title: "battery"},
		{Group: Loadpoint, Name: "lp-1", Title: "Carport"},
	}
	for i := range devices {
		d := &devices[i]
		if err := tx.Where(entity{Group: d.Group, Name: d.Name}).FirstOrCreate(d).Error; err != nil {
			return false, err
		}
	}

	end := now.Truncate(tariff.SlotDuration)
	var history []meter
	for t := dayStart(now).AddDate(0, 0, -6); t.Before(end); t = t.Add(tariff.SlotDuration) {
		hour := float64(t.Hour()) + float64(t.Minute())/60
		pv := 1.8 * max(0, math.Sin(math.Pi*(hour-6)/12))
		home := 0.12
		if hour >= 18 {
			home = 0.32
		}
		var charge, discharge, car float64
		if hour >= 9 && hour < 12 {
			charge = 0.45
		}
		if hour >= 19 && hour < 23 {
			discharge = 0.25
		}
		if hour >= 12 && hour < 15 {
			car = 0.9
		}
		grid := home + charge + car - pv - discharge
		for i, value := range [][2]float64{{pv, 0}, {home, 0}, {max(0, grid), max(0, -grid)}, {charge, discharge}, {car, 0}} {
			slot := meter{Meter: devices[i].Id, Timestamp: t.Unix(), Energy: value[0], ReturnEnergy: value[1], Recovered: slotMeasured}
			if devices[i].Group == Battery {
				charged := min(1, max(0, (hour-9)/3))
				discharged := min(1, max(0, (hour-19)/4))
				slot.SocTemp = new(35 + 45*(charged-discharged))
			}
			history = append(history, slot)
		}
	}

	return true, tx.CreateInBatches(history, 100).Error
}
