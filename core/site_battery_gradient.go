package core

import (
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/soc"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/config"
)

// batteryGradients returns the stores of the battery's learned charge and discharge gradients
func batteryGradients(dev config.Device[api.Meter]) (settings.Value[soc.Gradient], settings.Value[soc.Gradient]) {
	key := "battery." + dev.Config().Name + "."
	return settings.Value[soc.Gradient](key + "chargeGradient"), settings.Value[soc.Gradient](key + "dischargeGradient")
}

// learnBatteryGradient adds the battery measurement to its learner, capacity in kWh
func (site *Site) learnBatteryGradient(dev config.Device[api.Meter], power, batSoc, capacity float64) {
	name := dev.Config().Name

	l, ok := site.batteryLearners[name]
	if !ok {
		if site.batteryLearners == nil {
			site.batteryLearners = make(map[string]*soc.BatteryLearner)
		}
		charge, discharge := batteryGradients(dev)
		l = soc.NewBatteryLearner(site.log, deviceTitleOrName(dev), charge, discharge, eta)
		site.batteryLearners[name] = l
	}

	l.Update(time.Now(), power, batSoc, capacity*1e3)
}
