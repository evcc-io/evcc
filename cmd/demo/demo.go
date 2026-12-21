package demo

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/plugin/javascript"
)

var (
	//go:embed demo.sql
	demoSQL string

	//go:embed demo.js
	demoJS string
)

// Seed fills the database with the demo installation and a year of history up to now,
// and provides the live values to the shared javascript vm
func Seed(now time.Time) error {
	vm, err := javascript.RegisteredVM("shared", demoJS)
	if err != nil {
		return err
	}

	if err := db.Instance.Exec(demoSQL).Error; err != nil {
		return err
	}

	// settings are cached
	var rows []struct{ Key, Value string }
	if err := db.Instance.Table("settings").Find(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		settings.SetString(r.Key, r.Value)
	}

	// the database only exists after the regular time zone setup
	name, _ := settings.String(keys.Timezone)
	if time.Local, err = time.LoadLocation(name); err != nil {
		return err
	}

	s := newSim()
	if err := history(s, now.Local()); err != nil {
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

	// continue where the history ends
	_, err = vm.Run(fmt.Sprintf(
		"state.batterySoc = %.1f; state.heatpump.temp = %.1f; state.loadpoints[0].vehicleSoc = %.1f; state.loadpoints[1].vehicleSoc = %.1f;",
		s.soc, s.tank, s.cars[0].soc, s.cars[1].soc,
	))
	return err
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
