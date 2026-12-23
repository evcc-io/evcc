package demo

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/plugin/javascript"
	"gorm.io/gorm"
)

var (
	//go:embed demo.sql
	demoSQL string

	//go:embed demo.js
	demoJS string
)

// Seeded returns true if the database holds the demo installation
func Seeded() bool {
	return settings.Exists("demo") // set by demo.sql
}

// Seed fills an empty database with the demo installation and a year of history up to now
func Seed(now time.Time) error {
	var rows []struct{ Key, Value string }

	// all or nothing, a partly seeded database could not be completed
	if err := db.Instance.Transaction(func(tx *gorm.DB) error {
		// the schema already holds the home entity
		var used bool
		if err := tx.Raw(`SELECT EXISTS (
			SELECT 1 FROM configs UNION ALL
			SELECT 1 FROM settings UNION ALL
			SELECT 1 FROM sessions UNION ALL
			SELECT 1 FROM entities WHERE id > 1
		)`).Scan(&used).Error; err != nil {
			return err
		}
		if used {
			return errors.New("demo mode requires an empty database")
		}

		if err := tx.Exec(demoSQL).Error; err != nil {
			return err
		}

		if err := tx.Table("settings").Find(&rows).Error; err != nil {
			return err
		}

		var timezone string
		if err := tx.Table("settings").Where("key = ?", keys.Timezone).Pluck("value", &timezone).Error; err != nil {
			return err
		}
		loc, err := time.LoadLocation(timezone)
		if err != nil {
			return err
		}

		return history(tx, newSim(), now.In(loc))
	}); err != nil {
		return err
	}

	// settings are cached
	for _, r := range rows {
		settings.SetString(r.Key, r.Value)
	}

	return nil
}

// Start provides the live values to the shared javascript vm
func Start() error {
	vm, err := javascript.RegisteredVM("shared", demoJS)
	if err != nil {
		return err
	}

	javascript.Lock()
	defer javascript.Unlock()

	// power in W
	if err := vm.Set("demo", map[string]any{
		"pv":       func(i int) float64 { return 1e3 * pv(i, time.Now()) },
		"consumer": func(i int) float64 { return 1e3 * consumer(i, time.Now()) },
		"home":     func() float64 { return 1e3 * home(time.Now()) },
		"heat":     func() float64 { return 1e3 * heat(time.Now()) },
		"rates": map[string]any{
			"grid":        func() string { return rates(price) },
			"co2":         func() string { return rates(co2) },
			"temperature": func() string { return rates(temperature) },
			"solar":       func() string { return rates(func(t time.Time) float64 { return 1e3 * forecast(t) }) }, // W
		},
		"battery": map[string]float64{"power": 1e3 * batteryPower, "capacity": batteryCapacity},
	}); err != nil {
		return err
	}

	// continue with the last recorded values, meter ids as in demo.sql
	for _, v := range []struct {
		meter int
		state string
	}{
		{5, "batterySoc"},
		{12, "loadpoints[0].vehicleSoc"},
		{13, "loadpoints[1].vehicleSoc"},
		{14, "heatpump.temp"},
	} {
		var last []float64
		if err := db.Instance.Table("meters").Where("meter = ? AND soc_temp IS NOT NULL", v.meter).
			Order("ts DESC").Limit(1).Pluck("soc_temp", &last).Error; err != nil {
			return err
		}
		if len(last) == 0 {
			continue
		}
		if _, err := vm.Run(fmt.Sprintf("state.%s = %.1f", v.state, last[0])); err != nil {
			return err
		}
	}

	return nil
}

// rates returns the forecast of a tariff from today's midnight as json
func rates(value func(time.Time) float64) string {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	var res api.Rates
	for t := start; t.Before(start.Add(96 * time.Hour)); t = t.Add(slotDuration) {
		res = append(res, api.Rate{Start: t, End: t.Add(slotDuration), Value: value(t)})
	}

	b, _ := json.Marshal(res)
	return string(b)
}
