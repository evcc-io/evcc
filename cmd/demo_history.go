package cmd

import (
	"time"

	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/db"
	"gorm.io/gorm"
)

func seedDemoHistory(now time.Time) error {
	return db.Instance.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&session.Session{}).Count(&count).Error; err != nil || count != 0 {
			return err
		}
		seeded, err := metrics.SeedDemoHistory(tx, now)
		if err != nil || !seeded {
			return err
		}

		const historyDays = 40
		energy := [...]float64{12.5, 23, 16, 8.5, 19, 14}
		var sessions []session.Session
		for daysAgo := historyDays - 1; daysAgo >= 0; daysAgo-- {
			if daysAgo%10 == 3 {
				continue
			}
			day := now.AddDate(0, 0, -daysAgo)
			finished := time.Date(day.Year(), day.Month(), day.Day(), 13+daysAgo%7, 0, 0, 0, day.Location())
			if finished.After(now) {
				finished = now
			}
			duration := 2 * time.Hour
			created := finished.Add(-duration)
			if created.Day() != day.Day() {
				continue
			}
			i := daysAgo % len(energy)
			solar := float64(95 - 14*i)
			s := session.Session{
				Created: created, Finished: finished,
				Loadpoint: "Carport", Vehicle: "blue e-Golf", ChargedEnergy: energy[i],
				SolarPercentage: &solar, ChargeDuration: &duration,
			}
			if i%2 == 1 {
				s.Loadpoint, s.Vehicle = "Garage", "white Model 3"
			}
			sessions = append(sessions, s)
		}
		return tx.Create(&sessions).Error
	})
}
