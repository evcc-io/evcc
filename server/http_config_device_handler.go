package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"dario.cat/mergo"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/charger"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/curtailer"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/hems"
	hemsapi "github.com/evcc-io/evcc/hems/hems"
	"github.com/evcc-io/evcc/messenger"
	"github.com/evcc-io/evcc/meter"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/tempsensor"
	"github.com/evcc-io/evcc/util/auth"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/redact"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/evcc-io/evcc/vehicle"
	"github.com/gorilla/mux"
	"go.yaml.in/yaml/v4"
)

func devicesConfig[T any](class templates.Class, h config.Handler[T], hidePrivate bool) ([]map[string]any, error) {
	var res []map[string]any

	for _, dev := range h.Devices() {
		dc, err := deviceConfigMap(class, dev, hidePrivate)
		if err != nil {
			return nil, err
		}

		res = append(res, dc)
	}

	return res, nil
}

// devicesConfigHandler returns a device configurations by class
func devicesConfigHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)

	class, err := templates.ClassString(vars["class"])

	// TODO exclude loadpoints here
	if err == nil && class == templates.Loadpoint {
		err = fmt.Errorf("invalid class %s", class)
	}

	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// Check if private data should be hidden (default: true, showing private data)
	hidePrivate := r.URL.Query().Get("private") == "false"

	var res []map[string]any

	switch class {
	case templates.Meter:
		res, err = devicesConfig(class, config.Meters(), hidePrivate)

	case templates.Charger:
		res, err = devicesConfig(class, config.Chargers(), hidePrivate)

	case templates.Vehicle:
		res, err = devicesConfig(class, config.Vehicles(), hidePrivate)

	case templates.Circuit:
		res, err = devicesConfig(class, config.Circuits(), hidePrivate)

	case templates.Curtailer:
		res, err = devicesConfig(class, config.Curtailers(), hidePrivate)

	case templates.TempSensor:
		res, err = devicesConfig(class, config.TempSensors(), hidePrivate)

	case templates.Hems:
		res, err = devicesConfig(class, config.Hems(), hidePrivate)

	case templates.Tariff:
		res, err = devicesConfig(class, config.Tariffs(), hidePrivate)

	case templates.Messenger:
		res, err = devicesConfig(class, config.Messengers(), hidePrivate)
	}

	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	jsonWrite(w, res)
}

func deviceConfigMap[T any](class templates.Class, dev config.Device[T], hidePrivate bool) (map[string]any, error) {
	conf := dev.Config()

	dc := map[string]any{
		"name": conf.Name,
	}
	if conf.Type != "" {
		dc["type"] = conf.Type
	}

	if configurable, ok := dev.(config.ConfigurableDevice[T]); ok {
		// from database
		dc["id"] = configurable.ID()

		props, err := propsToMap(configurable.Properties())
		if err != nil {
			return nil, err
		}

		if err := mergo.Merge(&dc, props); err != nil {
			return nil, err
		}

		if conf.Type == typeTemplate {
			params, err := sanitizeMasked(class, conf.Other, hidePrivate)
			if err != nil {
				return nil, err
			}
			dc["config"] = params
		} else {
			// custom device, redact secrets only when private data is hidden
			config := maps.Clone(conf.Other)
			if hidePrivate {
				config = redact.Map(config)
				if yamlStr, ok := config["yaml"].(string); ok {
					config["yaml"] = redact.String(yamlStr)
				}
			}

			// extract title & icon if possible (user-defined vehicle embeds)
			if yamlStr, ok := conf.Other["yaml"].(string); ok && config["title"] == nil && config["icon"] == nil {
				var yamlData map[string]any
				if err := yaml.Unmarshal([]byte(yamlStr), &yamlData); err == nil {
					if title, ok := yamlData["title"].(string); ok {
						config["title"] = title
					}
					if icon, ok := yamlData["icon"].(string); ok {
						config["icon"] = icon
					}
				}
			}

			dc["config"] = config
		}
	}

	if dc["config"] == nil {
		// add title if available
		config := make(map[string]any)
		if title, ok := conf.Other["title"].(string); ok {
			config["title"] = title
		}
		// add icon if available
		if icon, ok := conf.Other["icon"].(string); ok {
			config["icon"] = icon
		}
		if len(config) > 0 {
			dc["config"] = config
		}
	}

	if conf.Type == typeTemplate {
		if tmpl, err := templateForConfig(class, conf.Other); err == nil && tmpl.Deprecated {
			dc["deprecated"] = true
		}
	}

	return dc, nil
}

func deviceConfig[T any](class templates.Class, id int, h config.Handler[T], hidePrivate bool) (map[string]any, error) {
	dev, err := h.ByName(config.NameForID(id))
	if err != nil {
		return nil, err
	}

	return deviceConfigMap(class, dev, hidePrivate)
}

// deviceConfigHandler returns a device configuration by class
func deviceConfigHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)

	class, err := templates.ClassString(vars["class"])
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	id, err := strconv.Atoi(vars["id"])
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// Check if private data should be hidden (default: true, showing private data)
	hidePrivate := r.URL.Query().Get("private") == "false"

	var res map[string]any

	switch class {
	case templates.Meter:
		res, err = deviceConfig(class, id, config.Meters(), hidePrivate)

	case templates.Charger:
		res, err = deviceConfig(class, id, config.Chargers(), hidePrivate)

	case templates.Vehicle:
		res, err = deviceConfig(class, id, config.Vehicles(), hidePrivate)

	case templates.Circuit:
		res, err = deviceConfig(class, id, config.Circuits(), hidePrivate)

	case templates.Curtailer:
		res, err = deviceConfig(class, id, config.Curtailers(), hidePrivate)

	case templates.TempSensor:
		res, err = deviceConfig(class, id, config.TempSensors(), hidePrivate)

	case templates.Hems:
		res, err = deviceConfig(class, id, config.Hems(), hidePrivate)

	case templates.Tariff:
		res, err = deviceConfig(class, id, config.Tariffs(), hidePrivate)

	case templates.Messenger:
		res, err = deviceConfig(class, id, config.Messengers(), hidePrivate)
	}

	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// TODO return application/yaml content type if type != template

	jsonWrite(w, res)
}

func deviceStatus[T comparable](name string, h config.Handler[T]) (T, error) {
	var zero T

	dev, err := h.ByName(name)
	if err != nil {
		return zero, err
	}

	instance := dev.Instance()

	// check if device instance is nil (https://github.com/golang/go/issues/46320#issuecomment-965970859)
	if rv := reflect.ValueOf(&instance); rv.Elem().IsZero() || rv.Elem().IsNil() {
		return zero, fmt.Errorf("instance %s not initialized", name)
	}

	return instance, nil
}

// deviceStatusHandler returns the device test status by class
func deviceStatusHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)

	class, err := templates.ClassString(vars["class"])
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	name := vars["name"]

	var instance any

	switch class {
	case templates.Meter:
		instance, err = deviceStatus(name, config.Meters())

	case templates.Charger:
		instance, err = deviceStatus(name, config.Chargers())

	case templates.Vehicle:
		instance, err = deviceStatus(name, config.Vehicles())

	case templates.Curtailer:
		instance, err = deviceStatus(name, config.Curtailers())

	case templates.TempSensor:
		instance, err = deviceStatus(name, config.TempSensors())

	case templates.Circuit, templates.Hems:
		// live values are published with the site state
		err = api.ErrNotAvailable

	case templates.Tariff:
		instance, err = deviceStatus(name, config.Tariffs())

	case templates.Messenger:
		instance, err = deviceStatus(name, config.Messengers())
	}

	if err != nil {
		if errors.Is(err, config.ErrNotFound) {
			jsonError(w, http.StatusNotFound, err)
			return
		}
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// bound the value-probe phase so a blocking getter cannot stall the response
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	jsonWrite(w, testInstance(ctx, instance))
}

func newDevice[T any](ctx context.Context, cancel context.CancelFunc, class templates.Class, req configReq, newFromConf newFromConfFunc[T], h config.Handler[T], force bool) (*config.Config, error) {
	typ, other, err := config.CustomDevice(req.Type, req.Other)
	if err != nil && !force {
		return nil, err
	}

	instance, err := newFromConf(ctx, typ, other)
	if err != nil && !force {
		return nil, err
	}

	conf, err := config.AddConfig(class, req.Serialise(), config.WithProperties(req.Properties))
	if err != nil {
		return nil, err
	}

	return &conf, h.Add(config.NewConfigurableDevice(&conf, instance, cancel))
}

// newHemsFactory adapts hems.NewFromConfig to the generic newFromConfFunc signature.
func newHemsFactory(site site.API) newFromConfFunc[hemsapi.API] {
	return func(ctx context.Context, typ string, other map[string]any) (hemsapi.API, error) {
		return hems.NewFromConfig(ctx, typ, other, site)
	}
}

// applyHems attaches the registered HEMS instance to the site and starts it
func applyHems(site site.API, id int) {
	dev, err := config.Hems().ByName(config.NameForID(id))
	if err != nil {
		return
	}

	instance := dev.Instance()
	site.SetHEMS(instance)

	// force-saved broken config has no instance
	if instance != nil {
		// republish when HEMS state updates
		instance.SetUpdated(func() {
			status := HemsStatus(true)
			status.Status = HemsLimits(instance)
			site.Publish(keys.Hems, status)
		})

		go instance.Run()
	}
}

// HemsLimits returns the publish payload for the limits stated by the HEMS.
func HemsLimits(instance api.HEMS) any {
	return struct {
		Dimmed              *bool    `json:"dimmed,omitempty"`
		Curtailed           *int     `json:"curtailed,omitempty"`
		MaxConsumptionPower *float64 `json:"maxConsumptionPower,omitempty"`
		MaxProductionPower  *float64 `json:"maxProductionPower,omitempty"`
	}{
		Dimmed:              hemsapi.Dimmed(instance),
		Curtailed:           instance.CurtailedPercent(),
		MaxConsumptionPower: instance.MaxConsumptionPower(),
		MaxProductionPower:  instance.MaxProductionPower(),
	}
}

// HemsStatus returns the publish payload for the configured flag.
func HemsStatus(configured bool) globalconfig.ConfigStatus {
	return globalconfig.ConfigStatus{
		Config: struct {
			Configured bool `json:"configured"`
		}{configured},
	}
}

// newDeviceHandler creates a new device by class
func newDeviceHandler(site site.API, authObject auth.Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)

		class, err := templates.ClassString(vars["class"])
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		req, err := decodeDeviceConfig(r.Body, class)
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		if !requireCriticalConfigAuth(w, r, authObject, class, req) {
			return
		}

		var conf *config.Config
		ctx, cancel, done := startDeviceTimeout()

		force := r.URL.Query().Get("force") == "true"

		switch class {
		case templates.Charger:
			conf, err = newDevice(ctx, cancel, class, req, charger.NewFromConfig, config.Chargers(), force)

		case templates.Meter:
			conf, err = newDevice(ctx, cancel, class, req, meter.NewFromConfig, config.Meters(), force)

		case templates.Vehicle:
			conf, err = newDevice(ctx, cancel, class, req, vehicle.NewFromConfig, config.Vehicles(), force)

		case templates.Circuit:
			conf, err = newDevice(ctx, cancel, class, req, circuit.NewFromConfig, config.Circuits(), force)

		case templates.Curtailer:
			conf, err = newDevice(ctx, cancel, class, req, curtailer.NewFromConfig, config.Curtailers(), force)

		case templates.TempSensor:
			conf, err = newDevice(ctx, cancel, class, req, tempsensor.NewFromConfig, config.TempSensors(), force)

		case templates.Hems:
			// a HEMS attached without a device config comes from evcc.yaml
			if existing, _ := config.ConfigurationByClass(templates.Hems); existing != nil || site.GetHEMS() != nil {
				err = errors.New("hems already configured")
			} else {
				conf, err = newDevice(ctx, cancel, class, req, newHemsFactory(site), config.Hems(), force)
			}

		case templates.Tariff:
			conf, err = newDevice(ctx, cancel, class, req, tariff.NewFromConfig, config.Tariffs(), force)

		case templates.Messenger:
			conf, err = newDevice(ctx, cancel, class, req, messenger.NewFromConfig, config.Messengers(), force)
		}

		if err != nil {
			cancel()
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		// prevent context from being cancelled
		close(done)

		setConfigDirty()

		if class == templates.Hems {
			applyHems(site, conf.ID)
			site.Publish(keys.Hems, HemsStatus(true))
		}

		res := struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}{
			ID:   conf.ID,
			Name: config.NameForID(conf.ID),
		}

		jsonWrite(w, res)
	}
}

func updateDevice[T any](ctx context.Context, cancel context.CancelFunc, id int, class templates.Class, req configReq, newFromConf newFromConfFunc[T], h config.Handler[T], force bool) error {
	dev, instance, merged, err := deviceInstanceFromMergedConfig(ctx, id, class, req, newFromConf, h)
	if err != nil {
		// allow force-updating if merged config exists
		if !force || merged == nil {
			return err
		}
	}

	configurable, ok := dev.(config.ConfigurableDevice[T])
	if !ok {
		return errors.New("not configurable")
	}

	return configurable.Replace(merged, instance, cancel, config.WithProperties(req.Properties))
}

// updateDeviceHandler updates database device's configuration by class
func updateDeviceHandler(site site.API, authObject auth.Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)

		class, err := templates.ClassString(vars["class"])
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		id, err := strconv.Atoi(vars["id"])
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		req, err := decodeDeviceConfig(r.Body, class)
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		if !configUnchanged(id, req) && !requireCriticalConfigAuth(w, r, authObject, class, req) {
			return
		}

		ctx, cancel, done := startDeviceTimeout()

		force := r.URL.Query().Get("force") == "true"

		switch class {
		case templates.Charger:
			err = updateDevice(ctx, cancel, id, class, req, charger.NewFromConfig, config.Chargers(), force)

		case templates.Meter:
			err = updateDevice(ctx, cancel, id, class, req, meter.NewFromConfig, config.Meters(), force)

		case templates.Vehicle:
			err = updateDevice(ctx, cancel, id, class, req, vehicle.NewFromConfig, config.Vehicles(), force)

		case templates.Circuit:
			err = updateDevice(ctx, cancel, id, class, req, circuit.NewFromConfig, config.Circuits(), force)

		case templates.Curtailer:
			err = updateDevice(ctx, cancel, id, class, req, curtailer.NewFromConfig, config.Curtailers(), force)

		case templates.TempSensor:
			err = updateDevice(ctx, cancel, id, class, req, tempsensor.NewFromConfig, config.TempSensors(), force)

		case templates.Hems:
			err = updateDevice(ctx, cancel, id, class, req, newHemsFactory(site), config.Hems(), force)

		case templates.Tariff:
			err = updateDevice(ctx, cancel, id, class, req, tariff.NewFromConfig, config.Tariffs(), force)

		case templates.Messenger:
			err = updateDevice(ctx, cancel, id, class, req, messenger.NewFromConfig, config.Messengers(), force)
		}

		setConfigDirty()

		if err != nil {
			cancel()
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		// prevent context from being cancelled
		close(done)

		if class == templates.Hems {
			applyHems(site, id)
		}

		res := struct {
			ID int `json:"id"`
		}{
			ID: id,
		}

		jsonWrite(w, res)
	}
}

func configurableDevice[T any](name string, h config.Handler[T]) (config.ConfigurableDevice[T], error) {
	dev, err := h.ByName(name)
	if err != nil {
		return nil, err
	}

	configurable, ok := dev.(config.ConfigurableDevice[T])
	if !ok {
		return nil, errors.New("not configurable")
	}

	return configurable, nil
}

func deleteDevice[T any](id int, h config.Handler[T]) error {
	name := config.NameForID(id)

	configurable, err := configurableDevice(name, h)
	if err != nil {
		return err
	}

	if err := configurable.Delete(); err != nil {
		return err
	}

	return h.Delete(name)
}

// cleanupSiteMeterRef removes a meter reference from site configuration
func cleanupSiteMeterRef(name string, get func() []string, set func([]string)) {
	var res []string
	refs := get()
	for _, ref := range refs {
		if ref != name {
			res = append(res, ref)
		}
	}
	if len(refs) != len(res) {
		set(res)
	}
}

// cleanupCircuitMeterRef removes a meter reference from circuit configuration
func cleanupCircuitMeterRef(name string) {
	for _, dev := range config.Circuits().Devices() {
		conf := dev.Config()

		if ref, _ := conf.Property("meter").(string); ref != name {
			continue
		}

		configurable, ok := dev.(config.ConfigurableDevice[api.Circuit])
		if !ok {
			continue
		}

		delete(conf.Other, "meter")

		if err := configurable.Update(conf.Other, dev.Instance()); err != nil {
			log.ERROR.Printf("cleanup circuit meter reference %s: %v", conf.Name, err)
		}
	}
}

// cleanupTariffRef removes a tariff reference from settings
func cleanupTariffRef(name string) {
	if !settings.Exists(keys.TariffRefs) {
		return
	}

	var refs globalconfig.TariffRefs
	if err := settings.Json(keys.TariffRefs, &refs); err != nil {
		return
	}

	for _, ref := range []*string{&refs.Grid, &refs.FeedIn, &refs.Co2, &refs.Planner, &refs.Temperature} {
		if *ref == name {
			*ref = ""
		}
	}
	refs.Solar = slices.DeleteFunc(refs.Solar, func(ref string) bool { return ref == name })

	settings.SetJson(keys.TariffRefs, refs)
}

// deleteMeter deletes a meter and removes all references to it
func deleteMeter(site site.API, id int) error {
	err := deleteDevice(id, config.Meters())

	// cleanup references
	name := config.NameForID(id)

	if site.GetGridMeterRef() == name {
		site.SetGridMeterRef("")
	}

	for _, fun := range []struct {
		get func() []string
		set func([]string)
	}{
		{site.GetPVMeterRefs, site.SetPVMeterRefs},
		{site.GetBatteryMeterRefs, site.SetBatteryMeterRefs},
		{site.GetAuxMeterRefs, site.SetAuxMeterRefs},
		{site.GetExtMeterRefs, site.SetExtMeterRefs},
		{site.GetConsumerMeterRefs, site.SetConsumerMeterRefs},
	} {
		cleanupSiteMeterRef(name, fun.get, fun.set)
	}

	for _, dev := range config.Loadpoints().Devices() {
		lp := dev.Instance()
		if lp != nil && lp.GetMeterRef() == name {
			lp.SetMeterRef("")
		}
	}

	cleanupCircuitMeterRef(name)

	return err
}

// cleanupDeviceRefsIn removes references to a deleted device from devices of the given handler
func cleanupDeviceRefsIn[T any](parentClass templates.Class, h config.Handler[T], class templates.Class, name string) {
	for _, dev := range h.Devices() {
		configurable, ok := dev.(config.ConfigurableDevice[T])
		if !ok {
			continue
		}

		conf := dev.Config()
		tmpl, err := templateForConfig(parentClass, conf.Other)
		if err != nil {
			continue
		}

		var changed bool
		for _, p := range tmpl.Params {
			if p.Type == templates.TypeDevice && strings.EqualFold(p.Class, class.String()) && conf.Other[p.Name] == name {
				delete(conf.Other, p.Name)
				changed = true
			}
		}

		if !changed {
			continue
		}

		if err := configurable.Update(conf.Other, dev.Instance()); err != nil {
			log.ERROR.Printf("cleanup %s reference %s: %v", class, conf.Name, err)
		}
	}
}

// cleanupDeviceRefs removes references to a deleted device from all devices referencing it through template params
func cleanupDeviceRefs(class templates.Class, name string) {
	cleanupDeviceRefsIn(templates.Charger, config.Chargers(), class, name)
	cleanupDeviceRefsIn(templates.Tariff, config.Tariffs(), class, name)
}

// deleteOwnedDevices deletes the devices a device references through template params
func deleteOwnedDevices(site site.API, class templates.Class, conf config.Named) {
	for refClass, names := range config.DeviceRefs(class, conf) {
		for _, name := range names {
			if err := deleteOwnedDevice(site, refClass, name); err != nil {
				log.ERROR.Printf("delete %s %s owned by %s: %v", refClass, name, conf.Name, err)
			}
		}
	}
}

func deleteOwnedDevice(site site.API, class templates.Class, name string) error {
	id, err := config.IDForName(name)
	if err != nil {
		return err
	}

	switch class {
	case templates.Charger:
		return deleteDevice(id, config.Chargers())
	case templates.Meter:
		return deleteMeter(site, id)
	case templates.Tariff:
		return deleteDevice(id, config.Tariffs())
	}

	return nil
}

// deleteDeviceHandler deletes a device from database by class
func deleteDeviceHandler(site site.API) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		h := config.Loadpoints()

		vars := mux.Vars(r)

		class, err := templates.ClassString(vars["class"])
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		id, err := strconv.Atoi(vars["id"])
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		var owned config.Named
		if conf, err := config.ConfigByID(id); err == nil {
			owned = conf.Named()
		}

		switch class {
		case templates.Charger:
			err = deleteDevice(id, config.Chargers())

			// cleanup references
			for _, dev := range h.Devices() {
				lp := dev.Instance()
				if lp != nil && lp.GetChargerRef() == config.NameForID(id) {
					lp.SetChargerRef("")
				}
			}

		case templates.Meter:
			err = deleteMeter(site, id)

		case templates.Vehicle:
			err = deleteDevice(id, config.Vehicles())

			// cleanup references
			for _, dev := range h.Devices() {
				lp := dev.Instance()
				if lp != nil && lp.GetDefaultVehicleRef() == config.NameForID(id) {
					lp.SetDefaultVehicleRef("")
				}
			}

		case templates.Circuit:
			var meterRef string
			if circuit, lookupErr := config.Circuits().ByName(config.NameForID(id)); lookupErr == nil {
				meterRef, _ = circuit.Config().Property("meter").(string)
			}

			err = deleteDevice(id, config.Circuits())

			// cleanup references
			for _, dev := range h.Devices() {
				lp := dev.Instance()
				if lp != nil && lp.GetCircuitRef() == config.NameForID(id) {
					lp.SetCircuitRef("")
				}
			}

			if err == nil && meterRef != "" && meterRef != site.GetGridMeterRef() {
				if meter, lookupErr := config.Meters().ByName(meterRef); lookupErr == nil {
					if configurable, ok := meter.(config.ConfigurableDevice[api.Meter]); ok {
						if delErr := deleteMeter(site, configurable.ID()); delErr != nil {
							log.ERROR.Printf("delete circuit meter %s: %v", meterRef, delErr)
						}
					}
				}
			}

		case templates.Curtailer:
			err = deleteDevice(id, config.Curtailers())

			// cleanup references
			cleanupSiteMeterRef(config.NameForID(id), site.GetCurtailerRefs, site.SetCurtailerRefs)

		case templates.TempSensor:
			err = deleteDevice(id, config.TempSensors())

			// cleanup references
			for _, dev := range h.Devices() {
				lp := dev.Instance()
				if lp != nil && lp.GetTempSensorRef() == config.NameForID(id) {
					lp.SetTempSensorRef("")
				}
			}

		case templates.Hems:
			err = deleteDevice(id, config.Hems())

		case templates.Tariff:
			err = deleteDevice(id, config.Tariffs())

			// cleanup references
			if err == nil {
				cleanupTariffRef(config.NameForID(id))
			}

		case templates.Messenger:
			err = deleteDevice(id, config.Messengers())
		}

		if err == nil {
			cleanupDeviceRefs(class, config.NameForID(id))
			deleteOwnedDevices(site, class, owned)
		}

		setConfigDirty()

		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		if class == templates.Hems {
			site.SetHEMS(nil)
			site.Publish(keys.Hems, HemsStatus(false))
		}

		// persist immediately to keep cleaned-up refs consistent with device config on unclean shutdown
		if err := settings.Persist(); err != nil {
			jsonError(w, http.StatusInternalServerError, err)
			return
		}

		res := struct {
			ID int `json:"id"`
		}{
			ID: id,
		}

		jsonWrite(w, res)
	}
}

func testConfig[T any](ctx context.Context, id int, class templates.Class, req configReq, newFromConf newFromConfFunc[T], h config.Handler[T]) (T, error) {
	if id == 0 {
		typ, other, err := config.CustomDevice(req.Type, req.Other)
		if err != nil {
			var zero T
			return zero, err
		}
		return newFromConf(ctx, typ, other)
	}

	_, instance, _, err := deviceInstanceFromMergedConfig(ctx, id, class, req, newFromConf, h)

	return instance, err
}

// testConfigHandler tests a configuration by class
func testConfigHandler(site site.API, authObject auth.Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := mux.Vars(r)

		class, err := templates.ClassString(vars["class"])
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		var id int
		if vars["id"] != "" {
			// test existing device with updated config
			id, err = strconv.Atoi(vars["id"])
			if err != nil {
				jsonError(w, http.StatusBadRequest, err)
				return
			}
		}

		req, err := decodeDeviceConfig(r.Body, class)
		if err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		if !requireCriticalConfigAuth(w, r, authObject, class, req) {
			return
		}

		var instance any
		ctx, cancel, done := startDeviceTimeout()

		switch class {
		case templates.Charger:
			instance, err = testConfig(ctx, id, class, req, charger.NewFromConfig, config.Chargers())

		case templates.Meter:
			instance, err = testConfig(ctx, id, class, req, meter.NewFromConfig, config.Meters())

		case templates.Vehicle:
			instance, err = testConfig(ctx, id, class, req, vehicle.NewFromConfig, config.Vehicles())

		case templates.Circuit:
			instance, err = testConfig(ctx, id, class, req, circuit.NewFromConfig, config.Circuits())

		case templates.Curtailer:
			instance, err = testConfig(ctx, id, class, req, curtailer.NewFromConfig, config.Curtailers())

		case templates.TempSensor:
			instance, err = testConfig(ctx, id, class, req, tempsensor.NewFromConfig, config.TempSensors())

		case templates.Hems:
			instance, err = testConfig(ctx, id, class, req, newHemsFactory(site), config.Hems())
			// the HEMS connects asynchronously, report whether the Energy Guard is reachable
			if w, ok := instance.(interface{ Wait(context.Context) error }); ok && err == nil {
				err = w.Wait(ctx)
			}

		case templates.Tariff:
			instance, err = testConfig(ctx, id, class, req, tariff.NewFromConfig, config.Tariffs())

		case templates.Messenger:
			instance, err = testConfig(ctx, id, class, req, messenger.NewFromConfig, config.Messengers())
		}

		if err != nil {
			cancel()
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		// prevent context from being cancelled during test
		close(done)
		defer cancel()

		// bound the value-probe phase so a blocking getter cannot stall the response
		probeCtx, probeCancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer probeCancel()

		jsonWrite(w, testInstance(probeCtx, instance))
	}
}
