package core

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/coordinator"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/planner"
	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/core/settings"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/core/soc"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/core/wrapper"
	"github.com/evcc-io/evcc/messenger"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/telemetry"
)

const (
	evChargeStart         = "start"      // update chargeTimer
	evChargeStop          = "stop"       // update chargeTimer
	evChargePower         = "power"      // update chargeRater
	evVehicleConnect      = "connect"    // vehicle connected
	evVehicleDisconnect   = "disconnect" // vehicle disconnected
	evVehicleSoc          = "soc"        // vehicle soc progress
	evVehicleUnidentified = "guest"      // vehicle unidentified
	evVehicleAsleep       = "asleep"     // vehicle doesn't charge

	pvTimer   = "pv"
	pvEnable  = "enable"
	pvDisable = "disable"

	phaseTimer   = "phase"
	phaseScale1p = "scale1p"
	phaseScale3p = "scale3p"

	timerInactive = "inactive"

	minActiveVoltage = 207 // minimum voltage at which a phase is treated as active

	maxSessionEnergy = 1e3 // kWh, above this a charge rater reading is treated as garbage

	chargerSwitchDuration = 60 * time.Second // allow out of sync during this timespan
	phaseSwitchDuration   = 60 * time.Second // allow out of sync and do not measure phases during this timespan
	welcomeChargeDuration = 60 * time.Second // keep charging enabled after connect for vehicles requiring it

	phaseScaleUpBuffer = 1.1 // min current headroom required before load management allows scaling up again

	// battery boost states
	boostDisabled = 0
	boostStart    = 1
	boostContinue = 2
	boostHold     = 3 // soc limit reached: stop draining but keep vehicle priority over recharging
)

// elapsed is the time an expired timer will be set to
var elapsed = time.Unix(0, 1)

// Poll modes
const pollInterval = 60 * time.Minute

// Task is the task type
type Task = func()

// Loadpoint is responsible for controlling charge depending on
// Soc needs and power availability.
type Loadpoint struct {
	clock    clock.Clock // mockable time
	bus      evbus.Bus   // event bus
	site     site.API
	pushChan chan<- messenger.Event // notifications
	uiChan   chan<- util.Param      // client push messages
	lpChan   chan<- *Loadpoint      // update requests
	lpQueued atomic.Bool            // update request waiting in lpChan
	log      *util.Logger

	rwMutex      atomic.Int64 // count reentrant RWMutex
	sync.RWMutex              // guard status
	vmu          sync.RWMutex // guard vehicle

	// exposed public configuration
	CircuitRef    string `mapstructure:"circuit"`    // Circuit reference
	ChargerRef    string `mapstructure:"charger"`    // Charger reference
	VehicleRef    string `mapstructure:"vehicle"`    // Vehicle reference
	MeterRef      string `mapstructure:"meter"`      // Charge meter reference
	TempSensorRef string `mapstructure:"tempSensor"` // Temp sensor reference (heating devices)

	Soc             loadpoint.SocConfig
	Enable, Disable loadpoint.ThresholdConfig
	Ui              loadpoint.UIConfig // display-only, not used in control logic

	// from yaml
	DefaultMode     api.ChargeMode `mapstructure:"mode"`            // Default charge mode, used for disconnect
	Title           string         `mapstructure:"title"`           // UI title
	Priority        int            `mapstructure:"priority"`        // Priority
	DemandPredictor string         `mapstructure:"demandPredictor"` // Heating demand predictor, empty: charger default

	// from yaml, deprecated
	GuardDuration_ time.Duration `mapstructure:"guardduration"` // ignored, present for compatibility
	Phases_        int           `mapstructure:"phases"`        // ignored, present for compatibility
	MinCurrent_    float64       `mapstructure:"minCurrent"`    // ignored, present for compatibility
	MaxCurrent_    float64       `mapstructure:"maxCurrent"`    // ignored, present for compatibility

	title                    string   // UI title
	priority                 int      // Priority
	limitSoc                 int      // Session limit for soc
	limitEnergy              float64  // Session limit for energy
	minSoc                   int      // Forced charging below this soc (heating: temperature), 0=disabled
	smartCostLimit           *float64 // always charge if consumption cost is below this value
	solarShare               float64  // share of min charging power that must be solar in pv mode (0..1)
	predictor                string   // heating demand predictor ("daily"/"weekday"/"temperature"), empty: charger default
	smartFeedInPriorityLimit *float64 // prevent charging if feed-in cost is above this value
	batteryBoost             int      // battery boost state
	batteryBoostLimit        int      // battery boost soc limit (0-100, 100=disabled)

	mode                api.ChargeMode
	alwaysCharge        api.AlwaysCharge // smart mode: charge continuously at least at min power
	socUpdated          time.Time        // Soc updated timestamp (poll: connected)
	vehicleDetect       time.Time        // Vehicle connected timestamp
	vehicleDetectTicker *clock.Ticker
	vehicleIdentifier   string

	charger          api.Charger
	chargeController api.PowerController
	dimApplied       dimState // last applied HEMS dim decision
	chargeTimer      api.ChargeTimer
	chargeRater      api.ChargeRater
	chargedAtStartup float64 // session energy at startup

	circuit        api.Circuit        // Circuit
	chargeMeter    *chargeMeter       // Charger usage meter
	tempSensor     api.Battery        // Temp sensor overriding charger temperature (heating devices)
	chargeEnergy   *metrics.Collector // Charger usage collector
	vehicle        api.Vehicle        // Currently active vehicle
	defaultVehicle api.Vehicle        // Default vehicle (disables detection)
	coordinator    coordinator.API
	socEstimator   *soc.Estimator // guarded by vmu

	// charge planning
	planner          *planner.Planner
	planTime         time.Time        // time goal
	planStrategy     api.PlanStrategy // plan strategy (precondition, continuous)
	planEnergy       float64          // Plan charge energy in kWh (dumb vehicles)
	planEnergyOffset float64          // already charged energy in kWh when plan was set
	planSlotEnd      time.Time        // current plan slot end time
	criticalSlotEnd  time.Time        // optimizer: deadline critical verdict held until
	planActive       bool             // charge plan exists and has a currently active slot
	planOverrunSent  bool             // notification has been sent already
	planLocked       PlanLock         // locked plan

	// optimizer
	suggestion        *types.Suggestion // optimizer suggestion for the current slot
	suggestionUpdated time.Time         // time the suggestion was received
	optimizerPlan     optimizerPlan     // optimizer charging schedule

	// cached state
	status         api.ChargeStatus // Charger status
	chargePower    float64          // Charging power
	connectedTime  time.Time        // Time when vehicle was connected
	connectPending bool             // connect notification deferred until vehicle detection settles
	welcomeUntil   time.Time        // welcome charge deadline, set until surplus confirms the session
	pvTimer        time.Time        // PV enabled/disable timer
	wakeUpTimer    *Timer           // Vehicle wake-up timeout

	// charge progress
	vehicleSoc              float64       // Vehicle or charger soc
	vehicleRange            int64         // Vehicle range in km
	chargeDuration          time.Duration // Charge duration
	connectedDuration       time.Duration // Connection duration
	energyMetrics           EnergyMetrics // Stats for charged energy by session
	chargeRemainingDuration time.Duration // Remaining charge duration
	chargeRemainingEnergy   float64       // Remaining charge energy in kWh
	progress                *Progress     // Step-wise progress indicator

	// session log
	db      *session.DB
	session *session.Session

	settings settings.Settings

	tasks *util.Queue[Task] // tasks to be executed
}

// NewLoadpointFromConfig creates a new loadpoint
func NewLoadpointFromConfig(log *util.Logger, settings settings.Settings, collector *metrics.Collector, other map[string]any) (*Loadpoint, error) {
	lp := NewLoadpoint(log, settings)
	if err := util.DecodeOther(other, lp); err != nil {
		return lp, err
	}

	// set vehicle polling mode
	switch lp.Soc.Poll.Mode {
	case loadpoint.PollCharging:
	case loadpoint.PollConnected, loadpoint.PollAlways:
		lp.log.WARN.Printf("poll mode '%s' may deplete your battery or lead to API misuse. USE AT YOUR OWN RISK.", lp.Soc.Poll)
	default:
		lp.Soc.Poll.Mode = loadpoint.PollCharging
	}

	// validate thresholds
	if lp.Enable.Threshold > lp.Disable.Threshold {
		lp.log.WARN.Printf("PV mode enable threshold (%.0fW) is larger than disable threshold (%.0fW)", lp.Enable.Threshold, lp.Disable.Threshold)
	} else if lp.Enable.Threshold > 0 {
		lp.log.WARN.Printf("PV mode enable threshold %.0fW > 0 will start PV charging on grid power consumption. Did you mean -%.0f?", lp.Enable.Threshold, lp.Enable.Threshold)
	}

	// choose sane default if mode is not set
	if lp.mode = lp.DefaultMode; lp.mode == "" {
		lp.mode = api.ModeOff
	}

	if lp.Priority > 0 {
		lp.setPriority(lp.Priority)
	}

	if lp.CircuitRef != "" {
		dev, err := config.Circuits().ByName(lp.CircuitRef)
		if err != nil {
			return lp, fmt.Errorf("circuit: %w", err)
		}
		lp.circuit = dev.Instance()
		if lp.circuit == nil {
			return lp, errors.New("missing circuit instance")
		}
	}

	if lp.MeterRef != "" {
		dev, err := config.Meters().ByName(lp.MeterRef)
		if err != nil {
			return lp, fmt.Errorf("meter: %w", err)
		}
		mt := dev.Instance()
		if mt == nil {
			return lp, errors.New("missing charge meter instance")
		}
		lp.chargeMeter = newChargeMeter(mt)
	}

	if lp.TempSensorRef != "" {
		dev, err := config.TempSensors().ByName(lp.TempSensorRef)
		if err != nil {
			return lp, fmt.Errorf("temp sensor: %w", err)
		}
		lp.tempSensor = dev.Instance()
		if lp.tempSensor == nil {
			return lp, errors.New("missing temp sensor instance")
		}
	}

	// default vehicle
	if lp.VehicleRef != "" {
		dev, err := config.Vehicles().ByName(lp.VehicleRef)
		if err != nil {
			return lp, fmt.Errorf("default vehicle: %w", err)
		}
		lp.defaultVehicle = dev.Instance()
		if lp.defaultVehicle == nil {
			// disabled vehicle
			lp.log.DEBUG.Printf("default vehicle '%s' is disabled", lp.VehicleRef)
		}
	}

	if lp.ChargerRef == "" {
		return lp, errors.New("missing charger")
	}

	dev, err := config.Chargers().ByName(lp.ChargerRef)
	if err != nil {
		return lp, fmt.Errorf("charger: %w", err)
	}
	lp.charger = dev.Instance()
	if lp.charger == nil {
		return lp, errors.New("missing charger instance")
	}

	// migrate deprecated default modes; a legacy default seeds always charge once, afterwards
	// the persisted value wins. The default itself becomes smart, disconnect no longer touches always charge
	var ac api.AlwaysCharge
	if lp.mode, ac = lp.normalizeMode(lp.mode); ac != "" {
		if _, err := lp.settings.String(keys.AlwaysCharge); err != nil {
			lp.alwaysCharge = ac
			lp.settings.SetString(keys.AlwaysCharge, string(ac))
		}
	}
	lp.DefaultMode, _ = lp.normalizeMode(lp.DefaultMode)

	lp.configureChargerType(lp.charger)
	// add collector
	if lp.chargeMeter != nil && collector != nil {
		lp.chargeEnergy = collector

		// drop stale readings when the meter no longer reports totals
		energy, returnEnergy := api.HasCap[api.MeterEnergy](lp.chargeMeter), api.HasCap[api.MeterReturnEnergy](lp.chargeMeter)
		if err := collector.SetCapabilities(energy, returnEnergy); err != nil {
			return lp, err
		}

		// classify heating devices before the first temperature arrives
		if err := collector.SetIsTemp(lp.chargerHasFeature(api.Heating)); err != nil {
			return lp, err
		}
	}

	if lp.chargeController == nil {
		return lp, errors.New("missing charger controller implementation")
	}

	// set title after collector is wired to refresh the metrics entity
	if lp.Title != "" {
		lp.setTitle(lp.Title)
	}

	if p := lp.DemandPredictor; p != "" {
		if !slices.Contains(demandPredictors, p) {
			return lp, fmt.Errorf("invalid demand predictor: %s", p)
		}
		lp.predictor = p
	}

	// phase switching defaults based on charger capabilities
	if !lp.ctrl().hasPhaseSwitching() {
		phases := lp.ctrl().getChargerPhysicalPhases()
		if phases == 0 {
			phases = 3 // default to 3p if no charger phases are known
		}

		lp.ctrl().phasesConfigured = phases
		lp.ctrl().phases = phases
	}

	return lp, nil
}

// NewLoadpoint creates a Loadpoint with sane defaults
func NewLoadpoint(log *util.Logger, settings settings.Settings) *Loadpoint {
	clock := clock.New()
	bus := evbus.New()

	lp := &Loadpoint{
		log:               log,      // logger
		settings:          settings, // settings
		clock:             clock,    // mockable time
		bus:               bus,      // event bus
		mode:              api.ModeOff,
		alwaysCharge:      api.AlwaysChargeOff,
		status:            api.StatusNone,
		batteryBoostLimit: 100, // disabled
		solarShare:        1,   // full surplus
		Soc: loadpoint.SocConfig{
			Poll: loadpoint.PollConfig{
				Interval: pollInterval,
				Mode:     loadpoint.PollCharging,
			},
		},
		Enable:      loadpoint.ThresholdConfig{Delay: time.Minute, Threshold: 0},     // t, W
		Disable:     loadpoint.ThresholdConfig{Delay: 3 * time.Minute, Threshold: 0}, // t, W
		progress:    NewProgress(0, 10),                                              // soc progress indicator
		coordinator: coordinator.NewDummy(),                                          // dummy vehicle coordinator
		tasks:       util.NewQueue[Task](),                                           // task queue
	}

	// default to current-based control until the charger type is configured
	ctrl := newCurrentController(lp)
	ctrl.minCurrent = 6  // A
	ctrl.maxCurrent = 16 // A
	lp.chargeController = ctrl

	return lp
}

// restoreSettings restores loadpoint settings
func (lp *Loadpoint) restoreSettings() {
	// deprecated yaml properties
	if lp.Phases_ > 0 {
		lp.log.WARN.Printf("ignoring deprecated phases: %d. please configure via UI", lp.Phases_)
	}
	if lp.MinCurrent_ > 0 {
		lp.log.WARN.Printf("ignoring deprecated minCurrent: %f. please configure via UI", lp.MinCurrent_)
	}
	if lp.MaxCurrent_ > 0 {
		lp.log.WARN.Printf("ignoring deprecated maxCurrent: %f. please configure via UI", lp.MaxCurrent_)
	}
	if lp.GuardDuration_ > 0 {
		lp.log.WARN.Printf("ignoring deprecated guardduration: %s. please configure via UI", lp.GuardDuration_)
	}

	// restore runtime configuration (database & yaml LPs)
	// always charge before mode: a legacy persisted mode re-seeds it, honoring the latest choice
	if v, err := lp.settings.String(keys.AlwaysCharge); err == nil && v != "" && lp.alwaysChargeSupported() {
		if ac, err := api.AlwaysChargeString(v); err == nil {
			lp.setAlwaysCharge(ac)
		}
	}
	if v, err := lp.settings.String(keys.Mode); err == nil && v != "" && lp.DefaultMode == api.ModeEmpty {
		if mode, err := api.ChargeModeString(v); err == nil {
			// migrate deprecated values, setMode persists the result
			mode, ac := lp.normalizeMode(mode)
			if ac != "" {
				lp.setAlwaysCharge(ac)
			}
			lp.setMode(mode)
		}
	}
	if v, err := lp.settings.Int(keys.Priority); err == nil {
		lp.setPriority(int(v))
	}
	if v, err := lp.settings.Int(keys.PhasesConfigured); err == nil && (v > 0 || lp.ctrl().hasPhaseSwitching()) {
		lp.setPhasesConfigured(int(v))
	}
	if v, err := lp.settings.Float(keys.MinCurrent); err == nil && v > 0 {
		lp.setMinCurrent(v)
	}
	if v, err := lp.settings.Float(keys.MaxCurrent); err == nil && v > 0 {
		lp.setMaxCurrent(v)
	}
	if v, err := lp.settings.Int(keys.LimitSoc); err == nil && v > 0 {
		lp.setLimitSoc(int(v))
	}
	if v, err := lp.settings.Int(keys.MinSoc); err == nil && v > 0 {
		lp.setMinSoc(int(v))
	}
	if v, err := lp.settings.Float(keys.LimitEnergy); err == nil && v > 0 {
		lp.setLimitEnergy(v)
	}
	if v, err := lp.settings.Float(keys.SmartCostLimit); err == nil {
		lp.setSmartCostLimit(&v)
	}
	if v, err := lp.settings.Float(keys.SolarShare); err == nil {
		lp.SetSolarShare(v)
	}
	if v, err := lp.settings.String(keys.DemandPredictor); err == nil {
		lp.predictor = v
	}
	if v, err := lp.settings.Float(keys.SmartFeedInPriorityLimit); err == nil {
		lp.setSmartFeedInPriorityLimit(&v)
	}
	if v, err := lp.settings.Int(keys.BatteryBoostLimit); err == nil {
		lp.SetBatteryBoostLimit(int(v))
	}

	var thresholds loadpoint.ThresholdsConfig
	if err := lp.settings.Json(keys.Thresholds, &thresholds); err == nil {
		lp.setThresholds(thresholds)
	}

	var socConfig loadpoint.SocConfig
	if err := lp.settings.Json(keys.Soc, &socConfig); err == nil {
		lp.setSocConfig(socConfig)
	}

	var ui loadpoint.UIConfig
	if err := lp.settings.Json(keys.UI, &ui); err == nil {
		lp.Ui = ui
	}

	t, err1 := lp.settings.Time(keys.PlanTime)
	v, err2 := lp.settings.Float(keys.PlanEnergy)
	if err1 == nil && err2 == nil {
		lp.setPlanEnergy(t, v)
	}

	// load plan strategy (continuous mode and precondition duration)
	var planStrategy api.PlanStrategy
	if err := lp.settings.Json(keys.PlanStrategy, &planStrategy); err == nil {
		lp.setPlanStrategy(planStrategy)
	}
}

// RequestUpdate requests site to update this loadpoint
func (lp *Loadpoint) RequestUpdate() {
	lp.requestUpdate()
}

// requestUpdate requests site to update this loadpoint
func (lp *Loadpoint) requestUpdate() {
	// queue each loadpoint at most once so the site queue sized to all loadpoints never overflows
	if lp.lpChan == nil || !lp.lpQueued.CompareAndSwap(false, true) {
		return
	}

	select {
	case lp.lpChan <- lp: // request loadpoint update
	default:
		lp.lpQueued.Store(false)
	}
}

// dequeued marks the update request as taken from the site queue so the loadpoint may request again
func (lp *Loadpoint) dequeued() *Loadpoint {
	lp.lpQueued.Store(false)
	return lp
}

// configureChargeController ensures the loadpoint's charge controller. Natively
// power-controlled chargers (api.PowerController) are driven by the controller
// as well- it writes power instead of current.
func (lp *Loadpoint) configureChargeController() {
	// keep the state-carrying controller created at construction
	if _, ok := lp.chargeController.(*CurrentController); !ok {
		lp.chargeController = newCurrentController(lp)
	}
}

// configureChargerType ensures that chargeMeter, Rate and Timer can use charger capabilities
func (lp *Loadpoint) configureChargerType(charger api.Charger) {
	var integrated bool

	lp.configureChargeController()

	// ensure charge meter exists
	if lp.chargeMeter == nil {
		integrated = true

		lp.chargeMeter = newChargeMeter(charger)
		if lp.chargeMeter.fake != nil {
			_ = lp.bus.Subscribe(evChargeStop, func() { lp.chargeMeter.fake.SetPower(0) })
		}
	}

	// ensure charge rater exists
	// measurement are obtained from separate charge meter if defined
	// (https://github.com/evcc-io/evcc/issues/2469)
	if rt, ok := api.Cap[api.ChargeRater](charger); ok && integrated {
		lp.chargeRater = rt

		// when restarting in the middle of charging session, use this as negative offset
		if f, err := rt.ChargedEnergy(); err == nil {
			lp.chargedAtStartup = f
		}
	} else {
		rt := wrapper.NewChargeRater(lp.log, lp.chargeMeter)
		_ = lp.bus.Subscribe(evChargePower, rt.SetChargePower)
		_ = lp.bus.Subscribe(evVehicleConnect, func() { rt.StartCharge(false) })
		_ = lp.bus.Subscribe(evChargeStart, func() { rt.StartCharge(true) })
		_ = lp.bus.Subscribe(evChargeStop, rt.StopCharge)
		lp.chargeRater = rt
	}

	// ensure charge timer exists
	if ct, ok := api.Cap[api.ChargeTimer](charger); ok {
		lp.chargeTimer = ct
	} else {
		ct := wrapper.NewChargeTimer()
		_ = lp.bus.Subscribe(evVehicleConnect, func() { ct.StartCharge(false) })
		_ = lp.bus.Subscribe(evChargeStart, func() { ct.StartCharge(true) })
		_ = lp.bus.Subscribe(evChargeStop, ct.StopCharge)
		lp.chargeTimer = ct
	}

	// add wakeup timer
	lp.wakeUpTimer = NewTimer()
}

// pushEvent sends push messages to clients
func (lp *Loadpoint) pushEvent(event string) {
	// test helper
	if lp.pushChan == nil {
		return
	}
	lp.pushChan <- messenger.Event{Event: event}
}

// maybePushVehicleConnect sends a deferred connect notification once vehicle
// detection has settled
func (lp *Loadpoint) maybePushVehicleConnect() {
	if !lp.connectPending {
		return
	}

	// hold while detection is still running and the vehicle is unidentified
	if lp.GetVehicle() == nil && !lp.vehicleDetect.IsZero() {
		return
	}

	lp.connectPending = false
	lp.pushEvent(evVehicleConnect)
}

// publish sends values to UI and databases
func (lp *Loadpoint) publish(key string, val any) {
	// test helper
	if lp.uiChan == nil {
		return
	}

	lp.uiChan <- util.Param{Key: key, Val: val}
}

// evChargeStartHandler sends external start event
func (lp *Loadpoint) evChargeStartHandler() {
	lp.log.INFO.Println("start charging ->")
	lp.pushEvent(evChargeStart)

	// charge status
	lp.publish(keys.ChargerStatusReason, api.ReasonUnknown)

	lp.stopWakeUpTimer()

	// soc update reset
	lp.socUpdated = time.Time{}

	// set created when first charging session segment starts
	lp.updateSession(func(session *session.Session) {
		if session.Created.IsZero() {
			session.Created = lp.clock.Now()
		}
		// capture start soc once available (may not be present at session start)
		if soc := lp.vehicleSoc; session.SocStart == nil && soc > 0 && !lp.chargerHasFeature(api.Heating) {
			session.SocStart = &soc
		}
	})
}

// evChargeStopHandler sends external stop event
func (lp *Loadpoint) evChargeStopHandler() {
	lp.log.INFO.Println("stop charging <-")
	lp.pushEvent(evChargeStop)

	// soc update reset
	util.ResetCached()
	lp.socUpdated = time.Time{}

	// reset pv enable/disable timer
	// https://github.com/evcc-io/evcc/issues/2289
	if !lp.pvTimer.Equal(elapsed) {
		lp.resetPVTimer()
	}

	lp.stopSession()
}

// evVehicleConnectHandler sends external start event
func (lp *Loadpoint) evVehicleConnectHandler() {
	lp.log.INFO.Printf("car connected")

	// duration
	lp.connectedTime = lp.clock.Now()
	lp.publish(keys.ConnectedDuration, time.Duration(0))

	// soc update reset
	lp.socUpdated = time.Time{}

	// charger may have reconfigured phases internally while disconnected
	if err := lp.ctrl().syncChargerPhases(!lp.ctrl().enabled); err != nil {
		lp.log.ERROR.Println(err)
	}

	// set default or start detection
	if !lp.chargerHasFeature(api.IntegratedDevice) {
		lp.vehicleDefaultOrDetect()
	}

	// immediately allow pv mode activity
	lp.elapsePVTimer()

	// create charging session
	lp.createSession()

	// reset energy-based charging plan offset
	lp.planEnergyOffset = 0

	// connect adds the loadpoint's demand
	lp.triggerOptimizer()
}

// evVehicleDisconnectHandler sends external start event
func (lp *Loadpoint) evVehicleDisconnectHandler() {
	lp.log.INFO.Println("car disconnected")

	// re-read energy from charger and re-persist session if values improved
	lp.finalizeSessionEnergy()

	// re-read odometer to catch delayed update (#30225)
	lp.vehicleOdometer()

	// session is persisted during evChargeStopHandler which runs before
	lp.clearSession()

	// clear locked plan goal on disconnect
	lp.clearPlanLock()

	// phases are unknown when vehicle disconnects
	lp.ctrl().ResetMeasuredPhases()

	// energy and duration
	lp.energyMetrics.Publish("session", lp)
	lp.publish(keys.ChargedEnergy, lp.GetChargedEnergy())
	lp.publish(keys.ConnectedDuration, lp.clock.Since(lp.connectedTime).Round(time.Second))

	// charge status
	lp.publish(keys.ChargerStatusReason, api.ReasonUnknown)

	// forget startup energy offset
	lp.chargedAtStartup = 0

	// the previous session's SoC must not satisfy limits on the next connection
	// skip for integrated devices: their SoC comes from the charger and the "disconnect" is the socket switching off
	if !lp.chargerHasFeature(api.IntegratedDevice) {
		lp.vehicleSoc = 0
		lp.publish(keys.VehicleSoc, 0.0)
	}

	// remove charger vehicle id and stop potential detection
	lp.setVehicleIdentifier("")
	lp.stopVehicleDetection()

	// set default mode on disconnect
	// skip for integrated devices: the "disconnect" here is just the socket
	// being switched off, not a vehicle being unplugged - keep the user's mode (#30187)
	if !lp.chargerHasFeature(api.IntegratedDevice) {
		lp.defaultMode()
	}

	// always charge once ends with the session; clear before default vehicle re-applies
	if lp.GetAlwaysCharge() == api.AlwaysChargeOnce {
		if err := lp.SetAlwaysCharge(api.AlwaysChargeOff); err != nil {
			lp.log.ERROR.Printf("always charge: %v", err)
		}
	}

	// set default vehicle (may be nil)
	lp.setActiveVehicle(lp.defaultVehicle)

	// soc update reset
	lp.socUpdated = time.Time{}

	// boost
	if err := lp.SetBatteryBoost(false); err != nil {
		lp.log.ERROR.Printf("battery boost: %v", err)
	}

	// reset session
	if !lp.chargerHasFeature(api.IntegratedDevice) {
		lp.SetLimitSoc(0)
		lp.SetLimitEnergy(0)
	}

	// mark plan slot as inactive
	// this will force a deletion of an outdated plan once plan time is expired in GetPlan()
	lp.setPlanActive(false)

	// disconnect removes the loadpoint's demand
	lp.triggerOptimizer()
}

// triggerOptimizer re-runs the optimizer when the loadpoint's profile changed.
// A burst of setters, e.g. on disconnect, is coalesced by optimizerUpdateAsync:
// triggers during a run collapse into a single re-run afterwards.
func (lp *Loadpoint) triggerOptimizer() {
	if lp.site != nil {
		lp.site.Optimize()
	}
}

// evVehicleSocProgressHandler sends external start event
func (lp *Loadpoint) evVehicleSocProgressHandler(soc float64) {
	if lp.progress.NextStep(soc) {
		lp.pushEvent(evVehicleSoc)
	}
}

// defaultMode executes the action
func (lp *Loadpoint) defaultMode() {
	lp.RLock()
	mode := lp.DefaultMode
	lp.RUnlock()

	if mode != "" && mode != lp.GetMode() {
		lp.SetMode(mode)
	}
}

// Prepare loadpoint configuration by adding missing helper elements
func (lp *Loadpoint) Prepare(site site.API, uiChan chan<- util.Param, pushChan chan<- messenger.Event, lpChan chan<- *Loadpoint) {
	lp.site = site
	lp.uiChan = uiChan
	lp.pushChan = pushChan
	lp.lpChan = lpChan

	// event handlers
	_ = lp.bus.Subscribe(evChargeStart, lp.evChargeStartHandler)
	_ = lp.bus.Subscribe(evChargeStop, lp.evChargeStopHandler)
	_ = lp.bus.Subscribe(evVehicleConnect, lp.evVehicleConnectHandler)
	_ = lp.bus.Subscribe(evVehicleDisconnect, lp.evVehicleDisconnectHandler)
	_ = lp.bus.Subscribe(evVehicleSoc, lp.evVehicleSocProgressHandler)

	// loadpoints built without the constructor have no settings store
	if lp.settings == nil {
		lp.settings = settings.NewMemorySettings()
	}

	// restore settings
	lp.restoreSettings()

	// publish initial values
	lp.publish(keys.Title, lp.GetTitle())
	lp.publish(keys.Mode, lp.GetMode())
	lp.publish(keys.AlwaysCharge, lp.GetAlwaysCharge())
	lp.publish(keys.Priority, lp.GetPriority())
	lp.publish(keys.MinCurrent, lp.GetMinCurrent())
	lp.publish(keys.MaxCurrent, lp.GetMaxCurrent())

	lp.publish(keys.EnableThreshold, lp.Enable.Threshold)
	lp.publish(keys.DisableThreshold, lp.Disable.Threshold)
	lp.publish(keys.EnableDelay, lp.Enable.Delay)
	lp.publish(keys.DisableDelay, lp.Disable.Delay)

	lp.publish(keys.UI, lp.Ui)

	if phases := lp.ctrl().getChargerPhysicalPhases(); phases != 0 {
		if configured := lp.ctrl().phasesConfigured; configured != phases && configured != 0 {
			lp.log.WARN.Printf("configured phases %d do not match physical phases %d", configured, phases)
		}
		lp.ctrl().phases = phases
		lp.ctrl().phasesConfigured = phases
	}

	lp.publish(keys.PhasesConfigured, lp.ctrl().phasesConfigured)
	lp.publish(keys.ChargerPhases1p3p, lp.ctrl().hasPhaseSwitching())
	lp.publish(keys.ChargerSinglePhase, lp.ctrl().getChargerPhysicalPhases() == 1)
	lp.publish(keys.PhasesActive, lp.ActivePhases())
	lp.publish(keys.SmartCostLimit, lp.smartCostLimit)
	lp.publish(keys.SolarShare, lp.solarShare)
	lp.publish(keys.SmartFeedInPriorityLimit, lp.smartFeedInPriorityLimit)
	lp.publishTimer(phaseTimer, 0, timerInactive)
	lp.publishTimer(pvTimer, 0, timerInactive)
	lp.publishEnergyStats()

	// charger features
	for _, f := range api.FeatureValues() {
		lp.publishChargerFeature(f)
	}

	// charger icon
	if c, ok := api.Cap[api.IconDescriber](lp.charger); ok {
		lp.publish(keys.ChargerIcon, c.Icon())
	} else {
		lp.publish(keys.ChargerIcon, nil)
	}

	// vehicle
	lp.unpublishVehicleIdentity()
	lp.unpublishVehicle()

	// assign and publish default vehicle
	if lp.defaultVehicle != nil {
		lp.setActiveVehicle(lp.defaultVehicle)
	}

	// reset detection state
	lp.publish(keys.VehicleDetectionActive, false)

	// restored settings
	lp.publish(keys.PlanTime, lp.planTime)
	lp.publish(keys.PlanEnergy, lp.planEnergy)
	lp.publish(keys.PlanStrategy, lp.planStrategy)
	lp.publish(keys.LimitSoc, lp.limitSoc)
	lp.publish(keys.LimitEnergy, lp.limitEnergy)
	lp.publish(keys.MinSoc, lp.minSoc)

	// planner
	lp.publish(keys.PlanActive, lp.planActive)

	// battery boost
	lp.publish(keys.BatteryBoost, lp.batteryBoost != boostDisabled)
	lp.publish(keys.BatteryBoostLimit, lp.batteryBoostLimit)

	// read initial charger state to prevent immediately disabling charger
	if enabled, err := lp.charger.Enabled(); err == nil {
		if enabled {
			// sync a defined current for use by pv mode without taking a charging decision
			ctrl := lp.ctrl()
			ctrl.enabled = enabled
			if err := ctrl.setMinCurrent(); err != nil {
				lp.log.ERROR.Printf("set min current: %v", err)
			}
		}
	} else {
		lp.log.ERROR.Printf("charger enabled: %v", err)
	}

	// set vehicle polling mode
	if lp.Soc.Poll.Mode != loadpoint.PollCharging {
		lp.log.WARN.Printf("poll mode '%s' may deplete your battery or lead to API misuse. USE AT YOUR OWN RISK.", lp.Soc.Poll)
	}

	// allow charger to access loadpoint
	if ctrl, ok := lp.charger.(loadpoint.Controller); ok {
		ctrl.LoadpointControl(lp)
	}
}

// connected returns the EVs connection state
func (lp *Loadpoint) connected() bool {
	status := lp.GetStatus()
	return status == api.StatusB || status == api.StatusC
}

// charging returns the EVs charging state
func (lp *Loadpoint) charging() bool {
	return lp.GetStatus() == api.StatusC
}

// PvChargeStarting reports a PV loadpoint that claimed surplus via a running
// enable timer but is not yet drawing it and has not reached its goal. See #31194, #31684.
func (lp *Loadpoint) PvChargeStarting() bool {
	lp.RLock()
	enabled := lp.ctrl().enabled
	// an elapsed timer means a delay was skipped, e.g. by a feed-in pause, not an
	// enable pending, hence such a loadpoint claims no surplus
	pvTimerRunning := !lp.pvTimer.IsZero() && !lp.pvTimer.Equal(elapsed)
	lp.RUnlock()

	if lp.GetMode() != api.ModeSmart || !lp.connected() || lp.chargeGoalReached(enabled) {
		return false
	}

	// enable timer running (not yet enabled)
	return !enabled && pvTimerRunning
}

// chargeGoalReached reports whether the loadpoint will not draw more: enabled
// but not charging, an energy limit reached, or soc at/above the limit (#31684).
func (lp *Loadpoint) chargeGoalReached(enabled bool) bool {
	// enabled but drawing nothing: it won't ramp up
	if enabled && !lp.charging() {
		return true
	}

	soc := lp.GetSoc()
	return lp.LimitEnergyReached() || (soc > 0 && soc >= float64(lp.EffectiveLimitSoc()))
}

// setStatus updates the internal charging state according to EV
func (lp *Loadpoint) setStatus(status api.ChargeStatus) {
	lp.Lock()
	defer lp.Unlock()
	lp.status = status
}

// socBasedPlanning returns true if vehicle soc (optionally from charger) and capacity are available
func (lp *Loadpoint) socBasedPlanning() bool {
	v := lp.GetVehicle()
	return (v != nil && v.Capacity() > 0) && (lp.vehicleHasSoc() || lp.vehicleSoc > 0)
}

// repeatingPlanning returns true if the current plan is a repeating plan
func (lp *Loadpoint) repeatingPlanning() bool {
	if !lp.socBasedPlanning() {
		return false
	}
	return lp.getPlanId() > 1
}

// vehicleHasSoc returns true if active vehicle supports returning soc, i.e. it is not an offline vehicle
func (lp *Loadpoint) vehicleHasSoc() bool {
	return lp.GetVehicle() != nil && !lp.vehicleHasFeature(api.Offline)
}

// remainingLimitEnergy returns missing energy amount in kWh if vehicle has a valid energy target
func (lp *Loadpoint) remainingLimitEnergy() (float64, bool) {
	limit := lp.getLimitEnergy()
	return max(0, limit-lp.getChargedEnergy()/1e3),
		limit > 0 && !lp.socBasedPlanning()
}

// LimitEnergyReached checks if target is configured and reached
func (lp *Loadpoint) LimitEnergyReached() bool {
	lp.RLock()
	defer lp.RUnlock()
	f, ok := lp.remainingLimitEnergy()
	return ok && f <= 0
}

// LimitSocReached returns true if the effective limit has been reached
func (lp *Loadpoint) LimitSocReached() bool {
	lp.RLock()
	defer lp.RUnlock()
	limit := lp.effectiveLimitSoc()
	return limit > 0 && limit < 100 && lp.vehicleSoc >= float64(limit)
}

// minSocNotReached checks if minimum is configured and not reached
func (lp *Loadpoint) minSocNotReached() bool {
	minSoc := lp.effectiveMinSoc()
	if minSoc == 0 {
		return false
	}

	if lp.vehicleSoc != 0 {
		active := lp.vehicleSoc < float64(minSoc)
		if active {
			lp.log.DEBUG.Printf("forced charging at vehicle soc %.0f%% (< %.0f%% min soc)", lp.vehicleSoc, float64(minSoc))
		}
		return active
	}

	v := lp.GetVehicle()
	if v == nil {
		return false
	}

	minEnergy := v.Capacity() * float64(minSoc) * 10 / soc.ChargeEfficiency
	return minEnergy > 0 && lp.getChargedEnergy() < minEnergy
}

// disableUnlessClimater disables the charger unless climate is active
func (lp *Loadpoint) disableUnlessClimater(ctrl api.PowerController) error {
	if lp.vehicleClimateActive() {
		return ctrl.SetPower(lp.effectiveMinPower())
	}
	return ctrl.SetPower(0)
}

// statusEvents converts the observed charger status change into a logical sequence of events
func statusEvents(prevStatus, status api.ChargeStatus) []string {
	res := make([]string, 0, 2)

	// changed from A - connected
	if prevStatus == api.StatusA || (status != api.StatusA && prevStatus == api.StatusNone) {
		res = append(res, evVehicleConnect)
	}

	// changed to C - start charging
	if status == api.StatusC {
		res = append(res, evChargeStart)
	}

	// changed from C - stop charging
	if prevStatus == api.StatusC {
		res = append(res, evChargeStop)
	}

	// changed to A - disconnected
	if status == api.StatusA {
		res = append(res, evVehicleDisconnect)
	}

	return res
}

// updateChargerStatus updates charger status and detects car connected/disconnected events
func (lp *Loadpoint) updateChargerStatus() error {
	statusChanges, err := lp.getStatusChanges()
	if err != nil || len(statusChanges) == 0 {
		return err
	}

	for _, status := range statusChanges {
		prevStatus := lp.GetStatus()
		lp.setStatus(status)

		for _, ev := range statusEvents(prevStatus, status) {
			lp.bus.Publish(ev)

			// send connect/disconnect events except during startup
			if prevStatus != api.StatusNone {
				switch ev {
				case evVehicleConnect:
					// defer notification until vehicle detection settles
					lp.connectPending = true
					if lp.needsWelcomeCharge() {
						lp.welcomeUntil = lp.clock.Now().Add(welcomeChargeDuration)
					}
				case evVehicleDisconnect:
					// a still-pending connect means the vehicle disconnected before
					// its notification was confirmed; omit both connect and disconnect
					if lp.connectPending {
						lp.connectPending = false
					} else {
						lp.pushEvent(evVehicleDisconnect)
					}
					lp.welcomeUntil = time.Time{}
				}
			}
		}
	}

	// update whenever there is a state change
	lp.ctrl().publishOfferedCurrent()

	return nil
}

// welcomeActive reports a running welcome charge
func (lp *Loadpoint) welcomeActive() bool {
	return lp.clock.Now().Before(lp.welcomeUntil)
}

// getStatusChanges checks charger status and returns a chronological list of status changes
func (lp *Loadpoint) getStatusChanges() ([]api.ChargeStatus, error) {
	var res []api.ChargeStatus

	status, err := lp.charger.Status()
	if err != nil {
		return nil, fmt.Errorf("charger status: %w", err)
	}

	lp.log.DEBUG.Printf("charger status: %s", status)

	// detect if charger status changed
	prevStatus := lp.GetStatus()

	// ignore charge interruption while switching phases. Status is left unchanged,
	// hence a real interruption is detected once the timespan has elapsed.
	ignore := status == api.StatusB && prevStatus == api.StatusC && !lp.ctrl().phaseSwitchCompleted()

	switch {
	case ignore:
		lp.log.DEBUG.Println("ignoring charge interruption during phase switch")
	case status != prevStatus:
		res = []api.ChargeStatus{status}
	}

	// check charger connection duration
	if ct, ok := api.Cap[api.ConnectionTimer](lp.charger); ok {
		d, err := ct.ConnectionDuration()
		if err != nil {
			return nil, fmt.Errorf("connection duration: %w", err)
		}

		defer func() { lp.connectedDuration = d }()

		// connection duration dropped without disconnect status, indicates intermediate disconnect
		if !ignore && status != api.StatusA && prevStatus != api.StatusA && d < lp.connectedDuration {
			lp.log.DEBUG.Printf("connection duration drop detected (%s -> %v)", lp.connectedDuration.Round(time.Second), d.Round(time.Second))
			res = []api.ChargeStatus{api.StatusA, status}
		}
	}

	return res, nil
}

// needsWelcomeCharge checks if either the charger or a vehicle requires a welcome charge
func (lp *Loadpoint) needsWelcomeCharge() bool {
	if lp.chargerHasFeature(api.WelcomeCharge) || hasFeature(lp.defaultVehicle, api.WelcomeCharge) {
		return true
	}

	// Enable charging on connect if any available vehicle requires it.
	// We're using the PV timer to disable after the welcome
	if !lp.chargerHasFeature(api.IntegratedDevice) {
		for _, v := range lp.availableVehicles() {
			if slices.Contains(v.Features(), api.WelcomeCharge) {
				lp.log.DEBUG.Printf("welcome charge: %s", v.GetTitle())
				return true
			}
		}
	}

	return false
}

// elapsePVTimer puts the pv enable/disable timer into elapsed state
func (lp *Loadpoint) elapsePVTimer() {
	if lp.pvTimer.Equal(elapsed) {
		return
	}

	lp.log.DEBUG.Printf("pv timer elapse")

	lp.pvTimer = elapsed
	lp.publishTimer(pvTimer, 0, timerInactive)
}

// resetPVTimer resets the pv enable/disable timer to disabled state
func (lp *Loadpoint) resetPVTimer(typ ...string) {
	if lp.pvTimer.IsZero() {
		return
	}

	msg := "pv timer reset"
	if len(typ) == 1 {
		msg = fmt.Sprintf("pv %s timer reset", typ[0])
	}
	lp.log.DEBUG.Println(msg)

	lp.pvTimer = time.Time{}
	lp.publishTimer(pvTimer, 0, timerInactive)
}

// TODO move up to timer functions
func (lp *Loadpoint) publishTimer(name string, delay time.Duration, action string) {
	timer := lp.pvTimer
	if name == phaseTimer {
		timer = lp.ctrl().phaseTimer
	}

	remaining := max(delay-lp.clock.Since(timer), 0)

	lp.publish(name+"Action", action)
	lp.publish(name+"Remaining", remaining)

	if action == timerInactive {
		lp.log.DEBUG.Printf("%s timer %s", name, action)
	} else {
		lp.log.DEBUG.Printf("%s %s in %v", name, action, remaining.Round(time.Second))
	}
}

// UpdateChargePowerAndCurrents updates charge meter power and currents for load management
func (lp *Loadpoint) UpdateChargePowerAndCurrents() float64 {
	power, err := backoff.RetryWithData(lp.chargeMeter.CurrentPower, modbus.Backoff())
	if err == nil {
		lp.Lock()
		lp.chargePower = power // update value if no error
		lp.Unlock()

		lp.log.DEBUG.Printf("charge power: %.0fW", power)
		lp.publish(keys.ChargePower, power)

		// https://github.com/evcc-io/evcc/issues/2153
		// https://github.com/evcc-io/evcc/issues/6986
		// https://github.com/evcc-io/evcc/issues/13378
		if power < -100 && lp.ctrl().shouldBeConsistent() {
			lp.log.WARN.Printf("charge power must not be negative: %.0f", power)
		}
	} else {
		power = 0
		lp.log.ERROR.Printf("charge power: %v", err)
	}

	// update charge currents
	lp.ctrl().updateChargeCurrents()

	return power
}

// updateChargeVoltages uses PhaseVoltages interface to count phases with nominal grid voltage
func (lp *Loadpoint) updateChargeVoltages() {
	phaseMeter, ok := api.Cap[api.PhaseVoltages](lp.chargeMeter)
	if !ok {
		return // don't guess
	}

	u1, u2, u3, err := phaseMeter.Voltages()
	if err != nil {
		// phaseSwitching devices may announce voltages but doesn't deliver
		if !errors.Is(err, api.ErrNotAvailable) {
			lp.log.ERROR.Printf("charge voltages: %v", err)
		}
		return
	}

	chargeVoltages := []float64{u1, u2, u3}
	lp.log.DEBUG.Printf("charge voltages: %.3gV", chargeVoltages)
	lp.publish(keys.ChargeVoltages, chargeVoltages)

	if lp.ctrl().hasPhaseSwitching() {
		return // we don't need the voltages, but publish
	}

	// without neutral, phase voltages don't reveal the connected phases
	if grid.NoNeutral() {
		return
	}

	a1, a2, a3 := u1 >= minActiveVoltage, u2 >= minActiveVoltage, u3 >= minActiveVoltage

	// Quine-McCluskey for (¬L1∧L2∧¬L3) ∨ (L1∧L2∧¬L3) ∨ (¬L1∧¬L2∧L3) ∨ (L1∧¬L2∧L3) ∨ (¬L1∧L2∧L3) -> ¬L1 ∧ L3 ∨ L2 ∧ ¬L3 ∨ ¬L2 ∧ L3
	if !a1 && a3 || a2 && !a3 || !a2 && a3 {
		lp.log.WARN.Printf("invalid phase wiring between charge meter and charger")
	}

	var phases int
	if a1 || a2 || a3 {
		phases = 3
	}
	if a1 && !a2 && !a3 {
		phases = 1
	}

	if phases >= 1 {
		lp.log.DEBUG.Printf("detected connected phases: %dp", phases)
		lp.ctrl().SetPhases(phases)
	}
}

// updateChargeEnergy feeds the energy collector, preferring meter totals
func (lp *Loadpoint) updateChargeEnergy() {
	var importTotal *float64
	if api.HasCap[api.MeterEnergy](lp.chargeMeter) {
		if f := lp.chargeMeterTotal(); f > 0 {
			lp.publish(keys.ChargeTotalImport, f)
			importTotal = &f
		}
	}

	if lp.chargeEnergy != nil {
		lp.chargeEnergy.AddEnergy(importTotal, nil, lp.chargePower)
		if v := lp.GetSoc(); v > 0 {
			lp.chargeEnergy.SetSocTemp(v, lp.chargerHasFeature(api.Heating))
		}
	}
}

// publish charged energy and duration
func (lp *Loadpoint) publishChargeProgress() {
	if f, err := lp.chargeRater.ChargedEnergy(); err == nil {
		// workaround for Go-E resetting during disconnect, see
		// https://github.com/evcc-io/evcc/issues/5092
		switch session := f - lp.chargedAtStartup; {
		case !lp.connected():
			// chargers like go-e keep the last session's energy while disconnected

		case session > maxSessionEnergy:
			// guard against meters reporting register garbage, see
			// https://github.com/evcc-io/evcc/issues/32159
			lp.log.WARN.Printf("ignoring implausible session energy: %.3fkWh", session)

		case session > 0:
			added, addedSolar := lp.energyMetrics.Update(session)
			if added > 0 {
				lp.log.DEBUG.Printf("session energy: %.3fkWh", f)
			}

			if telemetry.Enabled() && added > 0 {
				telemetry.UpdateEnergy(added, addedSolar)
			}
		}
	} else if !errors.Is(err, api.ErrNotAvailable) {
		lp.log.ERROR.Printf("charge rater: %v", err)
	}

	if d, err := lp.chargeTimer.ChargeDuration(); err == nil {
		lp.chargeDuration = d.Round(time.Second)
	} else if !errors.Is(err, api.ErrNotAvailable) {
		lp.log.ERROR.Printf("charge timer: %v", err)
	}

	// TODO check if "session" prefix required?
	lp.energyMetrics.Publish("session", lp)

	// TODO deprecated: use sessionEnergy instead
	lp.publish(keys.ChargedEnergy, lp.GetChargedEnergy())
	lp.publish(keys.ChargeDuration, lp.chargeDuration)

	lp.publishEnergyStats()
}

// publishEnergyStats publishes time-based energy statistics
func (lp *Loadpoint) publishEnergyStats() {
	if lp.chargeEnergy == nil {
		return
	}

	stats, err := lp.chargeEnergy.EnergyStats()
	if err != nil {
		lp.log.ERROR.Printf("energy stats: %v", err)
		return
	}

	lp.publish(keys.TodayEnergy, stats.Today)
	lp.publish(keys.Last24h, stats.Last24h)
	lp.publish(keys.Last7d, stats.Last7d)
}

// publish state of charge, remaining charge duration and range
//
// - online vehicle connected: this allows estimating remaining energy/duration
//   - either charger or vehicle provides soc
//   - estimator is responsible for querying both
//
// - offline or no vehicle connected (e.g. integrated device): missing capacity, hence no estimate
//   - charger may still provide soc
//   - no estimator
func (lp *Loadpoint) publishSocAndRange() {
	// consistent snapshot, the API may swap vehicle and estimator concurrently
	v, socEstimator := lp.getVehicleAndSocEstimator()

	socAndLimit := func(typ string, dev, limiter any) (*float64, *int64, error) {
		var socR *float64
		var limitR *int64
		var socErr error

		if battery, ok := api.Cap[api.Battery](dev); ok {
			if soc, err := soc.Guard(battery.Soc()); err == nil {
				socR = &soc

				// don't publish here in case it needs be updated by the estimator
				lp.log.DEBUG.Printf("%s soc: %.0f%%", typ, soc)

				if socLimiter, ok := api.Cap[api.SocLimiter](limiter); ok {
					if limit, err := socLimiter.GetLimitSoc(); err == nil {
						limitR = &limit

						lp.log.DEBUG.Printf("%s soc limit: %d%%", typ, limit)
						// https://github.com/evcc-io/evcc/issues/13349
						lp.publish(keys.VehicleLimitSoc, float64(limit))
					} else if !loadpoint.AcceptableError(err) {
						lp.log.ERROR.Printf("%s soc limit: %v", typ, err)
					}
				}
			} else {
				socErr = err

				if !loadpoint.AcceptableError(err) {
					lp.log.ERROR.Printf("charger soc: %v", err)
				}
			}
		}

		return socR, limitR, socErr
	}

	// temp sensor overrides charger temperature, charger keeps limit temperature
	typ, dev := "charger", any(lp.charger)
	if lp.tempSensor != nil {
		typ, dev = "tempsensor", lp.tempSensor
	}

	socR, limitR, _ := socAndLimit(typ, dev, lp.charger)
	if socR == nil && (lp.vehicleSocPollAllowed() || lp.chargerHasFeature(api.IntegratedDevice)) {
		var socErr error
		socR, limitR, socErr = socAndLimit("vehicle", v, v)

		// keep polling async vehicle APIs that return ErrMustRetry until a SoC
		// arrives, instead of waiting for the next interval
		if !errors.Is(socErr, api.ErrMustRetry) {
			lp.socUpdated = lp.clock.Now()
		}

		// range
		if vs, ok := api.Cap[api.VehicleRange](v); ok {
			if rng, err := vs.Range(); err == nil {
				lp.log.DEBUG.Printf("vehicle range: %dkm", rng)
				lp.vehicleRange = rng
				lp.publish(keys.VehicleRange, rng)
			} else if !loadpoint.AcceptableError(err) {
				lp.log.ERROR.Printf("vehicle range: %v", err)
			}
		}
	}

	if socEstimator != nil {
		// nil soc extrapolates from charged energy while vehicle api is unavailable;
		// don't overwrite a known soc while a freshly created estimator returns 0
		if soc := socEstimator.Soc(socR, lp.GetChargedEnergy()); socR != nil || soc > 0 {
			lp.vehicleSoc = soc
			lp.log.DEBUG.Printf("vehicle soc (estimator): %.0f%%", lp.vehicleSoc)
		}
	} else if socR != nil {
		lp.vehicleSoc = *socR
	}
	lp.publish(keys.VehicleSoc, lp.vehicleSoc)

	apiLimitSoc := 100
	if limitR != nil {
		apiLimitSoc = int(*limitR)
		// https://github.com/evcc-io/evcc/issues/13349
		lp.publish(keys.VehicleLimitSoc, float64(*limitR))
	}

	lp.RLock()
	planActive := lp.planActive
	limitEnergy, energyLimited := lp.remainingLimitEnergy()
	lp.RUnlock()

	limitSoc := lp.EffectiveLimitSoc()
	// an active plan slot charges past the session limit, unless the optimizer controls a non-smart mode
	if planActive && (lp.GetMode() == api.ModeSmart || lp.activeSuggestion() == nil) {
		limitSoc = max(limitSoc, lp.EffectivePlanSoc())
	}
	limitSoc = min(apiLimitSoc, limitSoc)

	var d time.Duration
	var e float64
	switch {
	case energyLimited:
		// energy-limited session without soc: remaining energy and duration follow
		// the limit, not the full capacity (#33627)
		e = limitEnergy
		if lp.charging() && lp.chargePower > 0 {
			d = time.Duration(e * 1e3 / lp.chargePower * float64(time.Hour)).Round(time.Second)
		}
	case socEstimator != nil:
		if lp.charging() && lp.chargePower > 0 {
			d = socEstimator.RemainingChargeDuration(float64(limitSoc), lp.chargePower)
		}
		e = socEstimator.RemainingChargeEnergy(limitSoc)
	case v != nil && v.Capacity() > 0 && lp.vehicleSoc > 0:
		if lp.charging() && lp.chargePower > 0 {
			d = soc.RemainingChargeDuration(float64(limitSoc), lp.chargePower, lp.vehicleSoc, v.Capacity())
		}
		e = soc.RemainingChargeEnergy(limitSoc, lp.vehicleSoc, v.Capacity())
	}
	lp.SetRemainingDuration(d)
	lp.SetRemainingEnergy(e)

	// trigger message after variables are updated
	lp.bus.Publish(evVehicleSoc, lp.vehicleSoc)
}

// addTask adds a single task to the queue
func (lp *Loadpoint) addTask(task func()) {
	// test guard
	if lp.tasks != nil {
		// don't add twice
		if t, ok := lp.tasks.First(); ok &&
			reflect.ValueOf(t).Pointer() == reflect.ValueOf(task).Pointer() {
			return
		}
		lp.tasks.Enqueue(task)
	}
}

// processTasks executes a single task from the queue
func (lp *Loadpoint) processTasks() {
	// test guard
	if lp.tasks != nil {
		if task, ok := lp.tasks.Dequeue(); ok {
			task()
		}
	}
}

// startWakeUpTimer starts wakeUpTimer
func (lp *Loadpoint) startWakeUpTimer() {
	if lp.vehicleHasFeature(api.WakeUpDisabled) {
		return
	}

	lp.log.DEBUG.Printf("wake-up timer: start")
	lp.wakeUpTimer.Start()
}

// stopWakeUpTimer stops wakeUpTimer
func (lp *Loadpoint) stopWakeUpTimer() {
	if lp.wakeUpTimer.Running() {
		lp.log.DEBUG.Printf("wake-up timer: stop")
		lp.wakeUpTimer.Stop()
	}
}

// Update is the main control function. It reevaluates meters and charger state
func (lp *Loadpoint) Update(sitePower, batteryPower float64, consumption, feedin api.Rates, batteryBuffered, batteryStart bool, autarky float64, effPrice, effCo2 *float64, dim *dimState) {
	// hold battery boost when SOC drops below the limit: stop draining the battery, but
	// keep the vehicle prioritised over recharging it (via sitePower priorityAdjustment)
	// until the vehicle disconnects or the limit is relaxed (see SetBatteryBoostLimit).
	// This holds the battery at the configured level instead of the naive on/off which
	// lets the battery recharge and oscillate (#30558).
	if boost := lp.GetBatteryBoost(); boost != boostDisabled && boost != boostHold {
		if limit := lp.GetBatteryBoostLimit(); limit < 100 {
			if batterySoc := lp.site.GetBatterySoc(); batterySoc < float64(limit) {
				lp.log.DEBUG.Printf("battery boost hold: soc below limit (%.0f%% < %d%%)", batterySoc, limit)
				lp.setBatteryBoost(boostHold)
			}
		}
	}

	// smart cost
	smartCostActive, smartCostNextStart := lp.checkSmartLimit(lp.GetSmartCostLimit(), consumption, true)
	lp.publish(keys.SmartCostActive, smartCostActive)
	lp.publish(keys.SmartCostNextStart, smartCostNextStart)

	smartFeedInPriorityActive, smartFeedInPriorityNextStart := lp.checkSmartLimit(lp.GetSmartFeedInPriorityLimit(), feedin, false)
	lp.publish(keys.SmartFeedInPriorityActive, smartFeedInPriorityActive)
	lp.publish(keys.SmartFeedInPriorityNextStart, smartFeedInPriorityNextStart)

	// long-running tasks
	lp.processTasks()

	// read and publish meters first- charge power and currents have already been updated by the site
	lp.updateChargeVoltages()
	lp.ctrl().phasesFromChargeCurrents()

	lp.energyMetrics.SetEnvironment(autarky, effPrice, effCo2)

	// update ChargeRater here to make sure initial meter update is caught
	lp.ctrl().publishOfferedCurrent()
	lp.bus.Publish(evChargePower, lp.chargePower)

	// update progress and soc before status is updated
	lp.publishChargeProgress()
	lp.PublishEffectiveValues()

	// §14a
	if dimmer, ok := api.Cap[api.Dimmer](lp.charger); ok {
		dimmed, err := dimmer.Dimmed()
		if err != nil {
			if errors.Is(err, api.ErrNotAvailable) {
				goto NO_DIM
			}
			lp.log.ERROR.Printf("dimmed: %v", err)
			return
		}

		if dim != nil {
			active := dim.dimActive(dimmer)

			// re-apply while dimmed if the limit decision changed
			if active != dimmed || active && lp.dimApplied != *dim {
				limit := dim.limit(dimmer)
				if err := dimmer.Dim(active, limit); err != nil {
					lp.log.ERROR.Printf("dim: %v", err)
					return
				}

				lp.dimApplied = *dim
				lp.publish(keys.Dimmed, active)
				lp.log.INFO.Printf("§14a dim: %t (%.0fW)", active, limit)
			}

			if active {
				return
			}
		}
	}

NO_DIM:
	// read and publish status
	err := lp.updateChargerStatus()
	if err != nil {
		lp.log.ERROR.Println(err)
		return
	}

	lp.publish(keys.VehicleWelcomeActive, lp.welcomeActive())
	lp.publish(keys.Connected, lp.connected())
	lp.publish(keys.Charging, lp.charging())

	lp.resetHeatingSession()

	if sr, ok := api.Cap[api.StatusReasoner](lp.charger); ok && lp.GetStatus() == api.StatusB {
		if r, err := sr.StatusReason(); err == nil {
			lp.publish(keys.ChargerStatusReason, r)
		} else {
			lp.log.ERROR.Printf("charger status reason: %v", err)
		}
	}

	// identify connected vehicle
	if lp.connected() && !lp.chargerHasFeature(api.IntegratedDevice) {
		// read identity and run associated action
		lp.identifyVehicle()

		// find vehicle by status for a couple of minutes after connecting
		if lp.vehicleUnidentified() {
			lp.identifyVehicleByStatus()
		}
	}

	// release deferred connect notification once detection has settled
	lp.maybePushVehicleConnect()

	// publish soc after updating charger status to make sure
	// initial update of connected state matches charger status
	lp.publishSocAndRange()

	ctrl, ok := lp.chargeController.(*CurrentController)
	if !ok {
		lp.log.ERROR.Println("missing current controller")
		return
	}

	// sync settings with charger
	corrected, err := ctrl.syncCharger()
	if err != nil {
		lp.log.ERROR.Println(err)
		return
	}
	if corrected {
		// charger was charging while disabled: elapse PV timer so the
		// loadpoint can immediately switch the charger if necessary
		lp.elapsePVTimer()
	}

	mode := lp.GetMode()
	lp.publish(keys.Mode, mode)
	lp.publish(keys.OptimizerControlled, lp.optimizerControlled())

	// update and publish plan without being short-circuited by modes etc.
	plannerActive := lp.plannerActive()

	// the optimizer schedules the plan itself, the planner only backstops it.
	// A stalled optimizer has no suggestion and releases the planner again.
	suggestion := lp.activeSuggestion()
	lateChargingHold := lp.lateChargingHold()
	var planGap bool
	if suggestion != nil {
		gap := !lateChargingHold && lp.optimizerPlanGap()
		// in smart mode the optimizer sets the power, a gap is bridged at the plan's instead of full power
		planGap = gap && mode == api.ModeSmart
		plannerActive = lp.planDeadlineCritical() || gap && !planGap
	}

	// a plan goal above the session limits is the optimizer's to reach, like the planner's slot is below
	optimizerPlan := suggestion != nil && mode == api.ModeSmart && lp.planActive

	// update and publish min soc not reached state
	minSocNotReached := lp.minSocNotReached()
	lp.publish(keys.MinSocNotReached, minSocNotReached)

	// surplus is only valid for the current cycle when provided by pv mode
	ctrl.resetSurplus()

	// execute loading strategy
	switch {
	case !lp.connected():
		// always disable charger if not connected
		// https://github.com/evcc-io/evcc/issues/105
		err = ctrl.SetPower(0)

	// welcome charge takes precedence over mode and limits
	case lp.welcomeActive():
		enforcePhases := ctrl.scalePhasesRequired()
		err = ctrl.SetPower(lp.effectiveMinPower())
		// enforcing fixed phases uses up the call, the welcome charge must not miss its connect cycle on the new phases (#34853)
		if enforcePhases && err == nil {
			err = ctrl.SetPower(lp.effectiveMinPower())
		}

	case mode == api.ModeOff:
		err = ctrl.SetPower(0)

	// minimum or target charging
	case minSocNotReached || plannerActive:
		err = ctrl.SetPower(ctrl.MaxPower())
		lp.elapsePVTimer() // let PV mode disable immediately afterwards

	// continuing at the next slot's power avoids switching phases for the gap only
	case planGap:
		err = lp.optimizerSetpoint(lp.optimizerPlanPower())
		lp.elapsePVTimer() // let PV mode disable immediately afterwards

	case lp.LimitEnergyReached() && !optimizerPlan:
		lp.log.DEBUG.Printf("limitEnergy reached: %.0fkWh > %0.1fkWh", lp.GetChargedEnergy()/1e3, lp.limitEnergy)
		err = lp.disableUnlessClimater(ctrl)

	case lp.LimitSocReached() && !optimizerPlan:
		lp.log.DEBUG.Printf("limitSoc reached: %.1f%% >= %d%%", lp.vehicleSoc, lp.EffectiveLimitSoc())
		err = lp.disableUnlessClimater(ctrl)

	// immediate charging- must be placed after limits are evaluated
	case mode == api.ModeNow:
		err = ctrl.SetPower(ctrl.MaxPower())

	case mode == api.ModeSmart:
		// surplus and cheap slots must not use up what late charging is to charge right before the plan time
		if lateChargingHold {
			lp.log.DEBUG.Println("late charging: holding back until the plan requires it")
			err = lp.disableUnlessClimater(ctrl)
			break
		}

		// optimizer decides start/stop and level, replacing the price limits
		if suggestion != nil {
			if handled, e := lp.optimizerCharging(suggestion); handled {
				err = e
				break
			}
			// surplus regime or stop: the pv loop below tracks the measured surplus
		}

		// cheap tariff
		if suggestion == nil && smartCostActive {
			rate, _ := consumption.At(time.Now())
			lp.log.DEBUG.Printf("smart consumption active: %.2f", rate.Value)
			err = ctrl.SetPower(ctrl.MaxPower())
			lp.elapsePVTimer() // let PV mode disable immediately afterwards
			break
		}

		// attractive feedin
		if suggestion == nil && smartFeedInPriorityActive {
			rate, _ := feedin.At(time.Now())
			lp.log.DEBUG.Printf("smart feed-in active: %.2f", rate.Value)

			if lp.GetAlwaysCharge().Active() {
				// minimize self-consumption to maximize feed-in by scaling down
				// to the absolute minimum of 1 phase at min current
				err = ctrl.SetPower(lp.effectiveMinPower())
			} else {
				err = ctrl.SetPower(0)
			}

			lp.ctrl().resetPhaseTimer()
			lp.elapsePVTimer() // let PV mode disable immediately afterwards
			break
		}

		// the optimizer plans the home battery- bufferSoc and bufferStartSoc must not
		// keep charging off the battery against its stop (#34606)
		if suggestion != nil {
			batteryBuffered, batteryStart = false, false
		}

		switch power := lp.pvTargetPower(ctrl, sitePower, batteryPower, batteryBuffered, batteryStart); {
		case power == 0 && lp.vehicleClimateActive():
			// climater keep-alive starts at the bottom of the envelope
			err = ctrl.SetPower(lp.effectiveMinPower())

		default:
			err = ctrl.SetPower(power)
		}
	}

	// Wake-up checks
	if ctrl.enabled && lp.status == api.StatusB &&
		// TODO take vehicle api limits into account
		!lp.chargerHasFeature(api.IntegratedDevice) && int(lp.vehicleSoc) < lp.EffectiveLimitSoc() {
		switch lp.wakeUpTimer.Elapsed() {
		case WakeUpTimerElapsed:
			lp.wakeUpVehicle()
		case WakeUpTimerFinished:
			lp.pushEvent(evVehicleAsleep)
		}
	}

	// effective disabled status
	// TODO use for §14a
	// if remoteDisabled != loadpoint.RemoteEnable {
	// 	lp.publish(keys.RemoteDisabled, remoteDisabled)
	// }

	// log any error
	if err != nil {
		lp.log.ERROR.Println(err)
	}
}
