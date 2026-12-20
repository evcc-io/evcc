package core

import (
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/soc"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
)

// settingsGradient stores a gradient in the settings
type settingsGradient struct {
	log *util.Logger
	key string
}

func (s settingsGradient) GetChargeGradient() soc.Gradient {
	var res soc.Gradient
	if err := settings.Json(s.key, &res); err != nil {
		return soc.Gradient{}
	}
	return res
}

func (s settingsGradient) SetChargeGradient(g soc.Gradient) {
	if err := settings.SetJson(s.key, g); err != nil {
		s.log.ERROR.Printf("%s: %v", s.key, err)
	}
}

// batteryGradients returns the stores of the battery's learned charge and discharge gradients
func batteryGradients(log *util.Logger, dev config.Device[api.Meter]) (settingsGradient, settingsGradient) {
	key := "battery." + dev.Config().Name + "."
	return settingsGradient{log, key + "chargeGradient"}, settingsGradient{log, key + "dischargeGradient"}
}

// learnBatteryGradient adds the battery measurement to its learner, capacity in kWh
func (site *Site) learnBatteryGradient(dev config.Device[api.Meter], power, batSoc, capacity float64) {
	name := dev.Config().Name

	l, ok := site.batteryLearners[name]
	if !ok {
		if site.batteryLearners == nil {
			site.batteryLearners = make(map[string]*soc.BatteryLearner)
		}
		charge, discharge := batteryGradients(site.log, dev)
		l = soc.NewBatteryLearner(site.log, charge, discharge, eta)
		site.batteryLearners[name] = l
	}

	l.Update(time.Now(), power, batSoc, capacity*1e3)
}
