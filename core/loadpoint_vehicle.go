package core

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/core/soc"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/util"
)

const (
	vehicleDetectInterval = 1 * time.Minute
	vehicleDetectDuration = 10 * time.Minute
)

// availableVehicles is the slice of vehicles from the coordinator that are available
func (lp *Loadpoint) availableVehicles() []api.Vehicle {
	if lp.coordinator == nil {
		return nil
	}
	return lp.coordinator.GetVehicles(true)
}

// coordinatedVehicles is the slice of vehicles from the coordinator
func (lp *Loadpoint) coordinatedVehicles() []api.Vehicle {
	if lp.coordinator == nil {
		return nil
	}
	return lp.coordinator.GetVehicles(false)
}

// setVehicleIdentifier updated the vehicle id as read from the charger
func (lp *Loadpoint) setVehicleIdentifier(id string) {
	if lp.vehicleIdentifier == id {
		return
	}

	lp.vehicleIdentifier = id
	lp.publish(keys.VehicleIdentity, id)

	if id != "" {
		lp.updateSession(func(session *session.Session) {
			session.Identifier = id
		})
	}
}

// identifyVehicle reads vehicle identification from charger
func (lp *Loadpoint) identifyVehicle() {
	identifier, ok := api.Cap[api.Identifier](lp.charger)
	if !ok {
		return
	}

	ids, err := identifier.Identify()
	if err != nil {
		lp.log.ERROR.Println("charger vehicle id:", err)
		return
	}

	ids = slices.DeleteFunc(ids, func(id string) bool { return id == "" })

	// vehicle removed
	if len(ids) == 0 {
		lp.setVehicleIdentifier("")
		return
	}

	// identity unchanged
	if slices.Contains(ids, lp.vehicleIdentifier) {
		return
	}

	lp.log.DEBUG.Println("charger vehicle id:", strings.Join(ids, ", "))

	// the charger may report multiple identities, e.g. rfid tag and vehicle id
	vehicle, id := lp.selectVehicleByID(ids...)
	if id == "" {
		id = ids[0]
	}

	lp.setVehicleIdentifier(id)

	if vehicle != nil {
		lp.stopVehicleDetection()

		// already active via a different detection path - avoid reapplying its mode
		if lp.GetVehicle() != vehicle {
			lp.setActiveVehicle(vehicle)
		}
	}
}

// selectVehicleByID selects the vehicle matching any of the given IDs and returns the matching ID
func (lp *Loadpoint) selectVehicleByID(ids ...string) (api.Vehicle, string) {
	vehicles := lp.coordinatedVehicles()

	// find exact match
	for _, id := range ids {
		for _, vehicle := range vehicles {
			if slices.ContainsFunc(vehicle.Identifiers(), func(vid string) bool {
				return strings.EqualFold(id, vid)
			}) {
				return vehicle, id
			}
		}
	}

	// find placeholder match
	for _, id := range ids {
		for _, vehicle := range vehicles {
			if slices.ContainsFunc(vehicle.Identifiers(), func(vid string) bool {
				// case insensitive match
				re, err := regexp.Compile("(?i)" + strings.ReplaceAll(vid, "*", ".*?"))
				if err != nil {
					lp.log.ERROR.Printf("vehicle id: %v", err)
					return false
				}

				return re.MatchString(id)
			}) {
				return vehicle, id
			}
		}
	}

	return nil, ""
}

// getVehicleAndSocEstimator returns the active vehicle and its SoC estimator as a consistent pair
func (lp *Loadpoint) getVehicleAndSocEstimator() (api.Vehicle, *soc.Estimator) {
	lp.vmu.RLock()
	defer lp.vmu.RUnlock()
	return lp.vehicle, lp.socEstimator
}

// newSocEstimator creates the SoC estimator of a vehicle, nil if not estimated
func (lp *Loadpoint) newSocEstimator(v api.Vehicle) *soc.Estimator {
	if v == nil || v.Capacity() <= 0 || (lp.Soc.Estimate != nil && !*lp.Soc.Estimate) {
		return nil
	}
	return soc.NewEstimator(lp.log, v).WithStore(vehicle.Settings(lp.log, v).ChargeGradient())
}

// ReplaceVehicle swaps the instance of the active vehicle after a config update.
// Mode, always charge and soc of the session are kept.
func (lp *Loadpoint) ReplaceVehicle(v api.Vehicle) {
	estimator := lp.newSocEstimator(v)

	lp.vmu.Lock()
	lp.vehicle = v
	lp.socEstimator = estimator
	lp.vmu.Unlock()

	lp.publish(keys.VehicleName, vehicle.Settings(lp.log, v).Name())
	lp.publish(keys.VehicleTitle, v.GetTitle())
	lp.publish(keys.PhasesActive, lp.ActivePhases())

	// capacity and limits may have changed
	lp.triggerOptimizer()
	lp.PublishEffectiveValues()

	lp.updateSession(func(session *session.Session) {
		session.Vehicle = v.GetTitle()
	})
}

// setActiveVehicle assigns the active vehicle, configures its SoC estimator and adds an odometer task
func (lp *Loadpoint) setActiveVehicle(v api.Vehicle) {
	// always start a fresh estimator, also when re-assigning the same vehicle
	estimator := lp.newSocEstimator(v)

	lp.vmu.Lock()

	prev := lp.vehicle

	from := "unknown"
	if lp.vehicle != nil {
		lp.coordinator.Release(lp.vehicle)
		from = lp.vehicle.GetTitle()
	}
	to := "unknown"
	if v != nil {
		lp.coordinator.Acquire(v)
		to = v.GetTitle()
	}

	lp.vehicle = v
	lp.socEstimator = estimator
	lp.vmu.Unlock()

	if from != to {
		lp.log.INFO.Printf("vehicle updated: %s -> %s", from, to)
	}

	// once is session- and vehicle-scoped: reset on vehicle change before the new vehicle's default applies
	if prev != nil && prev != v && lp.GetAlwaysCharge() == api.AlwaysChargeOnce {
		if err := lp.SetAlwaysCharge(api.AlwaysChargeOff); err != nil {
			lp.log.WARN.Printf("vehicle always charge: %v", err)
		}
	}

	if v != nil {
		lp.socUpdated = time.Time{}

		vs := vehicle.Settings(lp.log, v)
		lp.publish(keys.VehicleName, vs.Name())
		lp.publish(keys.VehicleTitle, v.GetTitle())

		// vehicle mode overrides the yaml onIdentify action
		mode, ok := v.OnIdentified().GetMode()
		if m := vs.GetMode(); m != "" {
			mode, ok = m, true
		}
		if ok && mode != "" {
			// strip deprecated pv/minpv aliases: yaml onIdentify must not persist always charge
			mode, _ := lp.normalizeMode(mode)
			lp.SetMode(mode)
		}

		if ac := vs.GetAlwaysCharge(); ac != "" {
			// apply on as once so the vehicle default ends with the session; explicit loadpoint on wins
			if ac == api.AlwaysChargeOn && lp.GetAlwaysCharge() != api.AlwaysChargeOn {
				ac = api.AlwaysChargeOnce
			}
			if err := lp.SetAlwaysCharge(ac); err != nil {
				lp.log.WARN.Printf("vehicle always charge: %v", err)
			}
		}

		lp.addTask(lp.vehicleOdometer)

		lp.progress.Reset()
	} else {
		lp.unpublishVehicleIdentity()
	}

	// re-publish vehicle settings
	lp.publish(keys.PhasesActive, lp.ActivePhases())

	// only reset published vehicle data when the active vehicle actually changes.
	// re-assigning the same default vehicle on reconnect must keep a known soc.
	if prev != v {
		lp.unpublishVehicle()

		// vehicle change alters the loadpoint's optimizer profile
		lp.triggerOptimizer()
	}

	// publish effective values
	lp.PublishEffectiveValues()

	lp.updateSession(func(session *session.Session) {
		if v != nil {
			session.Vehicle = v.GetTitle()
		}
	})
}

func (lp *Loadpoint) wakeUpVehicle() {
	// wake up charger or vehicle. First wakeupAttemptsLeft will be odd.
	charger, chargerCanWakeUp := api.Cap[api.Resurrector](lp.charger)
	vehicle, vehicleCanWakeUp := api.Cap[api.Resurrector](lp.GetVehicle())

	if lp.wakeUpTimer.wakeupAttemptsLeft%2 != 0 {
		if chargerCanWakeUp {
			lp.wakeUpResurrector(charger, "charger")
		} else if vehicleCanWakeUp {
			lp.wakeUpResurrector(vehicle, "vehicle")
		}
	} else {
		if chargerCanWakeUp && vehicleCanWakeUp {
			lp.wakeUpResurrector(vehicle, "vehicle")
		}
	}
}

func (lp *Loadpoint) wakeUpResurrector(resurrector api.Resurrector, name string) {
	lp.log.DEBUG.Printf("wake-up %s, attempts left: %d", name, lp.wakeUpTimer.wakeupAttemptsLeft)
	if err := resurrector.WakeUp(); err != nil {
		lp.log.ERROR.Printf("wake-up %s: %v", name, err)
	}
}

// unpublishVehicleIdentity resets published vehicle identification
func (lp *Loadpoint) unpublishVehicleIdentity() {
	lp.publish(keys.VehicleName, "")
	lp.publish(keys.VehicleTitle, "")
}

// unpublishVehicle resets published vehicle data
func (lp *Loadpoint) unpublishVehicle() {
	lp.setSoc(0)
	lp.vehicleRange = 0

	lp.publish(keys.VehicleClimaterActive, nil)
	lp.publish(keys.VehicleSoc, 0.0)
	lp.publish(keys.VehicleRange, int64(0))
	lp.publish(keys.VehicleLimitSoc, 0.0)
	lp.publish(keys.VehicleOdometer, 0.0)

	lp.setRemainingEnergy(0)
	lp.setRemainingDuration(0)
}

// vehicleHasFeature checks availability of vehicle feature
func (lp *Loadpoint) vehicleHasFeature(f api.Feature) bool {
	return hasFeature(lp.GetVehicle(), f)
}

// vehicleUnidentified returns true if there are associated vehicles and detection is running.
// It will also reset the api cache at regular intervals.
// Detection is stopped after maximum duration and the "guest vehicle" message dispatched.
func (lp *Loadpoint) vehicleUnidentified() bool {
	if lp.vehicle != nil || lp.vehicleDetect.IsZero() || len(lp.coordinatedVehicles()) == 0 {
		return false
	}

	// stop detection
	if lp.clock.Since(lp.vehicleDetect) > vehicleDetectDuration {
		lp.stopVehicleDetection()
		lp.pushEvent(evVehicleUnidentified)
		return false
	}

	// request vehicle api refresh while waiting to identify
	select {
	case <-lp.vehicleDetectTicker.C:
		lp.log.DEBUG.Println("vehicle api cache reset")
		util.ResetCached()
	default:
	}

	return true
}

// getDefaultVehicle resolves the default vehicle per use to follow runtime updates
func (lp *Loadpoint) getDefaultVehicle() api.Vehicle {
	if lp.defaultVehicle == nil {
		return nil
	}
	return vehicleInstance(lp.defaultVehicle)
}

// vehicleDefaultOrDetect will assign and update default vehicle or start detection
func (lp *Loadpoint) vehicleDefaultOrDetect() {
	if v := lp.getDefaultVehicle(); v != nil {
		// Always call setActiveVehicle even if defaultVehicle is already active.
		// This ensures a fresh SOC estimator is created on each vehicle connect,
		// which resets the estimator's initial values for the new charging session.
		// setActiveVehicle is safe to call repeatedly - it only logs when vehicle actually changes.
		lp.setActiveVehicle(v)
	} else if len(lp.coordinatedVehicles()) > 0 && lp.connected() {
		lp.startVehicleDetection()
	}
}

// startVehicleDetection reset connection timer and starts api refresh timer
func (lp *Loadpoint) startVehicleDetection() {
	// flush all vehicles before detection starts
	lp.log.DEBUG.Println("vehicle api cache reset")
	util.ResetCached()

	lp.vehicleDetect = lp.clock.Now()
	lp.vehicleDetectTicker = lp.clock.Ticker(vehicleDetectInterval)
	lp.publish(keys.VehicleDetectionActive, true)
}

// stopVehicleDetection expires the connection timer and ticker
func (lp *Loadpoint) stopVehicleDetection() {
	lp.vehicleDetect = time.Time{}
	if lp.vehicleDetectTicker != nil {
		lp.vehicleDetectTicker.Stop()
	}
	lp.publish(keys.VehicleDetectionActive, false)
}

// identifyVehicleByStatus validates if the active vehicle is still connected to the loadpoint
func (lp *Loadpoint) identifyVehicleByStatus() {
	if len(lp.coordinatedVehicles()) == 0 {
		return
	}

	vehicle := lp.coordinator.IdentifyVehicleByStatus()

	// the status query is slow, a vehicle assigned meanwhile (user selection) wins
	if vehicle == nil || lp.GetVehicle() != nil {
		return
	}

	lp.stopVehicleDetection()
	lp.setActiveVehicle(vehicle)
}

// vehicleOdometer updates odometer
func (lp *Loadpoint) vehicleOdometer() {
	if vs, ok := api.Cap[api.VehicleOdometer](lp.GetVehicle()); ok {
		if odo, err := vs.Odometer(); err == nil {
			lp.log.DEBUG.Printf("vehicle odometer: %.0fkm", odo)
			lp.publish(keys.VehicleOdometer, odo)

			// update session once odometer is read
			lp.updateSession(func(session *session.Session) {
				session.Odometer = &odo
			})
		} else if !loadpoint.AcceptableError(err) {
			lp.log.ERROR.Printf("vehicle odometer: %v", err)
		}
	}
}

// vehicleClimatePollAllowed determines if polling depending on mode and connection status
func (lp *Loadpoint) vehicleClimatePollAllowed() bool {
	if lp.charging() || lp.vehicleHasFeature(api.Streaming) {
		return true
	}

	return (lp.Soc.Poll.Mode == loadpoint.PollConnected || lp.Soc.Poll.Mode == loadpoint.PollAlways) && lp.connected()
}

// isSocPending reports a connected vehicle whose first SoC read has not been attempted yet.
// Bounded by socPendingTimeout so an unavailable vehicle api doesn't block charging.
// shortcut: reads socUpdated and connectedTime unlocked from the optimizer goroutine, guard them if this races in practice
func (lp *Loadpoint) isSocPending() bool {
	return lp.connected() && !lp.vehicleHasFeature(api.Offline) &&
		lp.socUpdated.IsZero() && lp.clock.Since(lp.connectedTime) < socPendingTimeout
}

// vehicleSocPollAllowed validates charging state against polling mode
func (lp *Loadpoint) vehicleSocPollAllowed() bool {
	if lp.vehicleHasFeature(api.Offline) {
		return false
	}

	// always update soc when charging
	if lp.charging() || lp.vehicleHasFeature(api.Streaming) {
		return true
	}

	// update if connected and soc unknown
	if lp.connected() && lp.socUpdated.IsZero() {
		return true
	}

	remaining := lp.Soc.Poll.Interval - lp.clock.Since(lp.socUpdated)

	honourUpdateInterval := lp.Soc.Poll.Mode == loadpoint.PollAlways ||
		lp.connected() && lp.Soc.Poll.Mode == loadpoint.PollConnected

	if honourUpdateInterval {
		if remaining > 0 {
			lp.log.DEBUG.Printf("next soc poll remaining time: %v", remaining.Truncate(time.Second))
		} else {
			return true
		}
	}

	return false
}

// vehicleClimateActive checks if vehicle has active climate request
func (lp *Loadpoint) vehicleClimateActive() bool {
	// skip climater detection entirely if the vehicle opts out
	if lp.vehicleHasFeature(api.ClimaterDisabled) {
		return false
	}

	if cl, ok := api.Cap[api.VehicleClimater](lp.GetVehicle()); ok && lp.vehicleClimatePollAllowed() {
		active, err := cl.Climater()
		if err == nil {
			if active {
				lp.log.DEBUG.Println("climater active")
			}

			lp.publish(keys.VehicleClimaterActive, active)
			return active
		}

		if !errors.Is(err, api.ErrNotAvailable) && !errors.Is(err, api.ErrAsleep) {
			lp.log.ERROR.Printf("climater: %v", err)
		}
	}

	return false
}
