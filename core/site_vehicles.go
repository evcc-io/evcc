package core

import (
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/samber/lo"
)

type planStruct struct {
	Soc  int       `json:"soc"`
	Time time.Time `json:"time"`
}

type vehicleStruct struct {
	Title          string              `json:"title"`
	Icon           string              `json:"icon,omitempty"`
	Capacity       float64             `json:"capacity,omitempty"`
	Efficiency     *float64            `json:"efficiency,omitempty"`
	Phases         int                 `json:"phases,omitempty"`
	Mode           api.ChargeMode      `json:"mode,omitempty"`
	AlwaysCharge   api.AlwaysCharge    `json:"alwaysCharge,omitempty"`
	MinSoc         int                 `json:"minSoc,omitempty"`
	LimitSoc       int                 `json:"limitSoc,omitempty"`
	MinCurrent     float64             `json:"minCurrent,omitempty"`
	MaxCurrent     float64             `json:"maxCurrent,omitempty"`
	Priority       int                 `json:"priority,omitempty"`
	Features       []string            `json:"features,omitempty"`
	Plan           *planStruct         `json:"plan,omitempty"`
	RepeatingPlans []api.RepeatingPlan `json:"repeatingPlans"`
	PlanStrategy   api.PlanStrategy    `json:"planStrategy"`
}

// publishVehicles returns a list of vehicle titles
func (site *Site) publishVehicles() {
	vv := site.Vehicles().Settings()
	res := make(map[string]vehicleStruct, len(vv))

	for _, v := range vv {
		instance := v.Instance()
		if instance == nil {
			continue
		}

		ac := instance.OnIdentified()

		var plan *planStruct
		if time, soc := v.GetPlanSoc(); !time.IsZero() {
			plan = &planStruct{
				Soc:  soc,
				Time: time,
			}
		}

		var efficiency *float64
		if eff, ok := v.ChargeGradient().Get().Efficiency(instance.Capacity() * 1e3); ok {
			efficiency = &eff
		}

		res[v.Name()] = vehicleStruct{
			Title:          instance.GetTitle(),
			Icon:           instance.Icon(),
			Capacity:       instance.Capacity(),
			Efficiency:     efficiency,
			Phases:         instance.Phases(),
			Mode:           v.GetMode(),
			AlwaysCharge:   v.GetAlwaysCharge(),
			MinSoc:         v.GetMinSoc(),
			LimitSoc:       v.GetLimitSoc(),
			MinCurrent:     ac.MinCurrent,
			MaxCurrent:     ac.MaxCurrent,
			Priority:       ac.Priority,
			Features:       lo.Map(instance.Features(), func(f api.Feature, _ int) string { return f.String() }),
			Plan:           plan,
			RepeatingPlans: v.GetRepeatingPlans(),
			PlanStrategy:   v.GetPlanStrategy(),
		}

		// publish effective plan strategy immediately for soc-based planning
		if lp := site.coordinator.Owner(instance); lp != nil {
			lp.PublishEffectiveValues()
		}
	}

	site.publish(keys.Vehicles, res)
}

// vehicleInstance returns the device instance, a vehicle disabled at runtime keeps one but must not be used
func vehicleInstance(dev config.Device[api.Vehicle]) api.Vehicle {
	if deviceProperties(dev).Disable {
		return nil
	}
	return dev.Instance()
}

// updateVehicles adds, removes or replaces a vehicle asynchronously
func (site *Site) updateVehicles(op config.Operation, dev config.Device[api.Vehicle]) {
	vehicle := dev.Instance()

	switch op {
	case config.OpAdd:
		// disabled vehicles have no instance
		if vehicle != nil {
			site.coordinator.Add(vehicle)
		}

	case config.OpDelete:
		site.coordinator.Delete(vehicle)

	case config.OpUpdate:
		// dev carries the replaced instance, a device deleted meanwhile has no current one
		var current api.Vehicle
		if d, err := config.Vehicles().ByName(dev.Config().Name); err == nil {
			current = vehicleInstance(d)
		}
		site.coordinator.Replace(vehicle, current)
	}

	// TODO remove vehicle from mqtt
	site.publishVehicles()
}

var _ site.Vehicles = (*vehicles)(nil)

type vehicles struct {
	log *util.Logger
}

func (vv *vehicles) Instances() []api.Vehicle {
	return config.Instances(config.Vehicles().Devices())
}

func (vv *vehicles) Settings() []vehicle.API {
	devs := config.Vehicles().Devices()

	res := make([]vehicle.API, 0, len(devs))
	for _, dev := range devs {
		// skip disabled vehicles
		if dev.Instance() == nil {
			continue
		}
		res = append(res, vehicle.Adapter(vv.log, dev))
	}

	return res
}

func (vv *vehicles) ByName(name string) (vehicle.API, error) {
	dev, err := config.Vehicles().ByName(name)
	if err != nil {
		return nil, err
	}

	return vehicle.Adapter(vv.log, dev), nil
}
