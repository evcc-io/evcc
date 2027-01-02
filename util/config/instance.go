package config

import (
	"fmt"

	evbus "github.com/asaskevich/EventBus"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/hems/hems"
)

var bus = evbus.New()

var instance struct {
	meters      *handler[api.Meter]
	chargers    *handler[api.Charger]
	vehicles    *handler[api.Vehicle]
	circuits    *handler[api.Circuit]
	curtailers  *handler[api.Curtailer]
	tempsensors *handler[api.Battery]
	hems        *handler[hems.API]
	messengers  *handler[api.Messenger]
	loadpoints  *handler[loadpoint.API]
	tariffs     *handler[api.Tariff]
}

func init() {
	Reset()
}

func Reset() {
	// drop subscribers of the previous handlers
	bus = evbus.New()

	instance.meters = &handler[api.Meter]{topic: "meter"}
	instance.chargers = &handler[api.Charger]{topic: "charger"}
	instance.vehicles = &handler[api.Vehicle]{topic: "vehicle"}
	instance.circuits = &handler[api.Circuit]{topic: "circuit"}
	instance.curtailers = &handler[api.Curtailer]{topic: "curtailer"}
	instance.tempsensors = &handler[api.Battery]{topic: "tempsensor"}
	instance.hems = &handler[hems.API]{topic: "hems"}
	instance.messengers = &handler[api.Messenger]{topic: "messenger"}
	instance.loadpoints = &handler[loadpoint.API]{topic: "loadpoint"}
	instance.tariffs = &handler[api.Tariff]{topic: "tariff"}
}

type Handler[T any] interface {
	Subscribe(fn func(Operation, Device[T]))
	Devices() []Device[T]
	Add(dev Device[T]) error
	Delete(name string) error
	ByName(name string) (Device[T], error)
}

func Meters() Handler[api.Meter] {
	return instance.meters
}

func Chargers() Handler[api.Charger] {
	return instance.chargers
}

func Vehicles() Handler[api.Vehicle] {
	return instance.vehicles
}

func Messengers() Handler[api.Messenger] {
	return instance.messengers
}

func Circuits() Handler[api.Circuit] {
	return instance.circuits
}

func Curtailers() Handler[api.Curtailer] {
	return instance.curtailers
}

func TempSensors() Handler[api.Battery] {
	return instance.tempsensors
}

func Hems() Handler[hems.API] {
	return instance.hems
}

func Loadpoints() Handler[loadpoint.API] {
	return instance.loadpoints
}

func Tariffs() Handler[api.Tariff] {
	return instance.tariffs
}

// Instances returns the instances of the given devices
func Instances[T any](devices []Device[T]) []T {
	res := make([]T, 0, len(devices))
	for _, dev := range devices {
		// skip disabled devices without instance
		if inst := dev.Instance(); any(inst) != nil {
			res = append(res, inst)
		}
	}
	return res
}

// Instance returns the instance of the named device
func Instance[T any](h Handler[T], name string) (T, error) {
	var zero T

	dev, err := h.ByName(name)
	if err != nil {
		return zero, err
	}

	if inst := dev.Instance(); any(inst) != nil {
		return inst, nil
	}

	return zero, fmt.Errorf("%s not available (disabled or failed)", name)
}
