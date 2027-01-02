package messenger

import (
	"fmt"
	"maps"
	"reflect"
	"strings"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
)

// Event is a notification event
type Event struct {
	Loadpoint  *int // optional loadpoint id
	Event      string
	Attributes map[string]any // optional event-specific template attributes
	State      []util.Param   // cache state at the time the event was raised
}

type Vehicles interface {
	// ByName returns a single vehicle adapter by name
	ByName(string) (vehicle.API, error)
}

// Hub subscribes to event notifications and sends them to client devices
type Hub struct {
	definitions globalconfig.MessagingEvents
	vehicles    Vehicles
}

// NewHub creates push hub with definitions and receiver
func NewHub(cc globalconfig.MessagingEvents, vv Vehicles) (*Hub, error) {
	// keep only enabled events
	filtered := make(globalconfig.MessagingEvents, len(cc))

	for k, v := range cc {
		if !v.Disabled {
			filtered[k] = v
		}
	}

	// instantiate all event templates
	for k, v := range filtered {
		if _, err := template.New("out").Funcs(sprig.FuncMap()).Parse(v.Title); err != nil {
			return nil, fmt.Errorf("invalid event title: %s (%w)", k, err)
		}
		if _, err := template.New("out").Funcs(sprig.FuncMap()).Parse(v.Msg); err != nil {
			return nil, fmt.Errorf("invalid event message: %s (%w)", k, err)
		}
	}

	h := &Hub{
		definitions: filtered,
		vehicles:    vv,
	}

	return h, nil
}

// senders reads the registry per event to follow messengers added, updated or deleted at runtime
func (h *Hub) senders() []api.Messenger {
	var res []api.Messenger
	for _, dev := range config.Messengers().Devices() {
		// a messenger disabled at runtime keeps its instance
		if c, ok := dev.(config.ConfigurableDevice[api.Messenger]); ok && c.Properties().Disable {
			continue
		}
		if inst := dev.Instance(); inst != nil {
			res = append(res, inst)
		}
	}
	return res
}

// apply applies the event template to the content to produce the actual message
func (h *Hub) apply(ev Event, tmpl string) (string, error) {
	attr := make(map[string]any)

	// loadpoint id
	if ev.Loadpoint != nil {
		attr["loadpoint"] = *ev.Loadpoint + 1
	}

	// get all values from the event's cache state
	for _, p := range ev.State {
		if p.Loadpoint == nil || ev.Loadpoint == p.Loadpoint {
			val := p.Val

			// resolve pointers (https://github.com/evcc-io/evcc/issues/24688)
			if rv := reflect.ValueOf(p.Val); rv.Kind() == reflect.Pointer && !rv.IsNil() {
				val = rv.Elem().Interface()
			}

			attr[p.Key] = val
		}
	}

	// add missing attributes
	if name, ok := attr["vehicleName"].(string); ok {
		if v, err := h.vehicles.ByName(name); err == nil {
			attr["vehicleLimitSoc"] = v.GetLimitSoc()
			attr["vehicleMinSoc"] = v.GetMinSoc()
			attr["vehiclePlanTime"], attr["vehiclePlanSoc"] = v.GetPlanSoc()

			// a vehicle saved with a broken config has no instance
			if instance := v.Instance(); instance != nil {
				attr["vehicleTitle"] = instance.GetTitle()
				attr["vehicleIcon"] = instance.Icon()
				attr["vehicleCapacity"] = instance.Capacity()
			}
		}
	}

	// event-specific attributes override cache values
	maps.Copy(attr, ev.Attributes)

	return util.ReplaceFormatted(tmpl, attr)
}

// Run is the Hub's main publishing loop
func (h *Hub) Run(events <-chan Event) {
	log := util.NewLogger("push")

	for ev := range events {
		senders := h.senders()
		if len(senders) == 0 {
			continue
		}

		definition, ok := h.definitions[ev.Event]
		if !ok {
			continue
		}

		title, err := h.apply(ev, definition.Title)
		if err != nil {
			log.ERROR.Printf("invalid title template for %s: %v", ev.Event, err)
			continue
		}

		msg, err := h.apply(ev, definition.Msg)
		if err != nil {
			log.ERROR.Printf("invalid message template for %s: %v", ev.Event, err)
			continue
		}

		if strings.TrimSpace(msg) == "" {
			continue
		}

		for _, sender := range senders {
			go sender.Send(title, msg)
		}
	}
}
