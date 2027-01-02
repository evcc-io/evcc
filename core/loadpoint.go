package core

import (
	"errors"
	"fmt"
	"math"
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
	"github.com/evcc-io/evcc/core/vehicle"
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
	evChargerEnable       = "enable"     // charger enabled
	evChargeCurrent       = "current"    // update fakeChargeMeter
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

	minActiveCurrent = 1.0 // minimum current at which a phase is treated as active
	minActiveVoltage = 207 // minimum voltage at which a phase is treated as active

	maxSessionEnergy = 1e3 // kWh, above this a charge rater reading is treated as garbage

	chargerSwitchDuration = 60 * time.Second // allow out of sync during this timespan
	phaseSwitchDuration   = 60 * time.Second // allow out of sync and do not measure phases during this timespan
	welcomeChargeDuration = 60 * time.Second // keep charging enabled after connect for vehicles requiring it
	socPendingTimeout     = 2 * time.Minute  // hold the optimizer at most this long for the first SoC read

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
	vmu          sync.RWMutex // guard vehicle, socEstimator and vehicleSoc; never take lp.mu while holding it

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
	minCurrent               float64  // PV mode: start current	Min+PV mode: min current
	maxCurrent               float64  // Max allowed current. Physically ensured by the charger
	phasesConfigured         int      // Charger configured phase mode 0/1/3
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
	enabled             bool             // Charger enabled state
	phases              int              // Charger enabled phases, guarded by mutex
	measuredPhases      int              // Charger physically measured phases
	observedPhases      int              // Highest measured phases since vehicle connected
	offeredCurrent      float64          // Charger current limit
	socUpdated          time.Time        // Soc updated timestamp (poll: connected)
	vehicleDetect       time.Time        // Vehicle connected timestamp
	chargerSwitched     time.Time        // Charger enabled/disabled timestamp
	phasesSwitched      time.Time        // Phase switch timestamp
	vehicleDetectTicker *clock.Ticker
	vehicleIdentifier   string

	charger         api.Charger
	dimApplied      dimState // last applied HEMS dim decision
	chargeTimer     api.ChargeTimer
	chargeRater     api.ChargeRater
	energyCounter   sessionCounter[float64]
	durationCounter sessionCounter[time.Duration]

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
	chargeCurrents []float64        // Phase currents
	connectedTime  time.Time        // Time when vehicle was connected
	connectPending bool             // connect notification deferred until vehicle detection settles
	welcomeUntil   time.Time        // welcome charge deadline, set until surplus confirms the session
	pvTimer        time.Time        // PV enabled/disable timer
	phaseTimer     time.Time        // 1p3p switch timer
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
	if !lp.hasPhaseSwitching() {
		phases := lp.getChargerPhysicalPhases()
		if phases == 0 {
			phases = 3 // default to 3p if no charger phases are known
		}

		lp.phasesConfigured = phases
		lp.phases = phases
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
		minCurrent:        6,   // A
		maxCurrent:        16,  // A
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
	if v, err := lp.settings.Int(keys.PhasesConfigured); err == nil && (v > 0 || lp.hasPhaseSwitching()) {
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

// configureChargerType ensures that chargeMeter, Rate and Timer can use charger capabilities
func (lp *Loadpoint) configureChargerType(charger api.Charger) {
	var integrated bool

	// ensure charge meter exists
	if lp.chargeMeter == nil {
		integrated = true

		lp.chargeMeter = newChargeMeter(charger)
		if lp.chargeMeter.fake != nil {
			_ = lp.bus.Subscribe(evChargeCurrent, lp.evChargeCurrentWrappedMeterHandler)
			_ = lp.bus.Subscribe(evChargeStop, func() { lp.chargeMeter.fake.SetPower(0) })
		}
	}

	// ensure charge rater exists
	// measurement are obtained from separate charge meter if defined
	// (https://github.com/evcc-io/evcc/issues/2469)
	if rt, ok := api.Cap[api.ChargeRater](charger); ok && integrated {
		lp.chargeRater = rt

		// when restarting in the middle of charging session, use this as negative offset
		lp.energyCounter.native = true
		lp.energyCounter.setOffset(nil, rt.ChargedEnergy)
	} else {
		rt := wrapper.NewChargeRater(lp.log, lp.chargeMeter)
		_ = lp.bus.Subscribe(evChargePower, rt.SetChargePower)
		_ = lp.bus.Subscribe(evVehicleConnect, func() { rt.StartCharge(false) })
		_ = lp.bus.Subscribe(evChargerEnable, rt.EnableCharge)
		_ = lp.bus.Subscribe(evChargeStart, func() { rt.StartCharge(true) })
		_ = lp.bus.Subscribe(evChargeStop, rt.StopCharge)
		lp.chargeRater = rt
	}

	// ensure charge timer exists
	if ct, ok := api.Cap[api.ChargeTimer](charger); ok {
		lp.chargeTimer = ct
		lp.durationCounter = sessionCounter[time.Duration]{native: true, known: true}
	} else {
		ct := wrapper.NewChargeTimer()
		// the transaction cannot start before connect
		_ = lp.bus.Subscribe(evVehicleConnect, ct.ResetCharge)
		_ = lp.bus.Subscribe(evChargerEnable, ct.EnableCharge)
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

	// charging requires a running transaction
	lp.energyCounter.start()
	lp.durationCounter.start()

	// soc update reset
	lp.socUpdated = time.Time{}

	// set created when first charging session segment starts
	lp.updateSession(func(session *session.Session) {
		if session.Created.IsZero() {
			session.Created = lp.clock.Now()
		}
		// capture start soc once available (may not be present at session start)
		if soc := lp.GetSoc(); session.SocStart == nil && soc > 0 && !lp.chargerHasFeature(api.Heating) {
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
	if err := lp.syncChargerPhases(!lp.enabled); err != nil {
		lp.log.ERROR.Println(err)
	}

	// set default or start detection
	if !lp.chargerHasFeature(api.IntegratedDevice) {
		lp.vehicleDefaultOrDetect()
	}

	// immediately allow pv mode activity
	lp.elapsePVTimer()

	// charger session values are undefined until the transaction starts
	lp.energyCounter.connect(lp.readChargedEnergy)
	lp.durationCounter.connect(lp.readChargeDuration)

	// create charging session
	lp.createSession()

	// reset energy-based charging plan offset
	lp.planEnergyOffset = 0

	// connect adds the loadpoint's demand
	lp.triggerOptimizer()
}

// evVehicleDisconnectHandler clears the vehicle session on disconnect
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
	lp.Lock()
	lp.observedPhases = 0
	lp.resetMeasuredPhases()
	lp.Unlock()

	// energy and duration
	lp.energyMetrics.Publish("session", lp)
	lp.publish(keys.ChargedEnergy, lp.GetChargedEnergy())
	lp.publish(keys.ConnectedDuration, lp.clock.Since(lp.connectedTime).Round(time.Second))

	// charge status
	lp.publish(keys.ChargerStatusReason, api.ReasonUnknown)

	// the previous session's SoC must not satisfy limits on the next connection
	// skip for integrated devices: their SoC comes from the charger and the "disconnect" is the socket switching off
	if !lp.chargerHasFeature(api.IntegratedDevice) {
		lp.setSoc(0)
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

	// unplugging from status B skips evChargeStopHandler
	if !lp.pvTimer.Equal(elapsed) {
		lp.resetPVTimer()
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

// evChargeCurrentHandler publishes the offered current
func (lp *Loadpoint) evChargeCurrentHandler(current float64) {
	if !lp.enabled {
		current = 0
	}
	lp.publish(keys.OfferedCurrent, current)
}

// evChargeCurrentWrappedMeterHandler updates the dummy charge meter's charge power.
// This simplifies the main flow where the charge meter can always be treated as present.
// It assumes that the charge meter cannot consume more than total household consumption.
// If physical charge meter is present this handler is not used.
// The actual value is published by the evChargeCurrentHandler
func (lp *Loadpoint) evChargeCurrentWrappedMeterHandler(current float64) {
	power := grid.CurrentToPower(current, lp.ActivePhases())

	// if disabled we cannot be charging
	if !lp.enabled || !lp.charging() {
		power = 0
	}

	// handler only called if charge meter was replaced by dummy
	lp.chargeMeter.fake.SetPower(power)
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
	_ = lp.bus.Subscribe(evChargeCurrent, lp.evChargeCurrentHandler)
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

	if phases := lp.getChargerPhysicalPhases(); phases != 0 {
		if lp.phasesConfigured != phases && lp.phasesConfigured != 0 {
			lp.log.WARN.Printf("configured phases %d do not match physical phases %d", lp.phasesConfigured, phases)
		}
		lp.phases = phases
		lp.phasesConfigured = phases
	}

	lp.publish(keys.PhasesConfigured, lp.phasesConfigured)
	lp.publish(keys.ChargerPhases1p3p, lp.hasPhaseSwitching())
	lp.publish(keys.ChargerSinglePhase, lp.getChargerPhysicalPhases() == 1)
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
		if lp.enabled = enabled; enabled {
			// set defined current for use by pv mode
			_ = lp.setLimit(lp.effectiveMinCurrent())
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

func (lp *Loadpoint) setAndPublishEnabled(enabled bool) {
	if enabled != lp.enabled {
		lp.log.DEBUG.Printf("charger %s", status[enabled])
		lp.enabled = enabled
	}
	lp.publish(keys.Enabled, enabled)
}

// syncCharger updates charger status and synchronizes it with expectations
func (lp *Loadpoint) syncCharger() error {
	enabled, err := lp.charger.Enabled()
	if err != nil {
		return fmt.Errorf("charger enabled: %w", err)
	}

	shouldBeConsistent := lp.shouldBeConsistent()

	if shouldBeConsistent {
		defer func() {
			lp.setAndPublishEnabled(enabled)
		}()
	}

	// #1: check charger logic, fix charger state if necessary (for chargers that start charging while being disabled).
	// A continuous device runs on its own schedule, so status C without evcc's enable is normal there.
	if !enabled && lp.charging() && lp.phaseSwitchCompleted() && !lp.chargerHasFeature(api.Continuous) {
		lp.log.WARN.Println("charger logic error: disabled but charging")

		// treat as enabled when charging for further validations
		enabled = true

		if shouldBeConsistent {
			if err := lp.charger.Enable(true); err != nil { // also enable charger to correct internal state
				return fmt.Errorf("charger enable: %w", err)
			}

			lp.elapsePVTimer() // elapse PV timer so loadpoint can immediately switch charger if necessary
			return nil
		}
	}

	// #2: sync charger
	switch {
	case enabled && lp.enabled:
		// sync max current
		var (
			current float64
			err     error
		)

		// use chargers actual set current if available
		cg, isCg := api.Cap[api.CurrentGetter](lp.charger)
		if isCg {
			if current, err = cg.GetMaxCurrent(); err == nil {
				// smallest adjustment most PWM-Controllers can do is: 100%÷256×0,6A = 0.234A
				if delta := math.Abs(lp.offeredCurrent - current); delta > 0.23 {
					if shouldBeConsistent && delta >= 1 {
						lp.log.WARN.Printf("charger logic error: current mismatch (got %.3gA, expected %.3gA) - make sure your interval is at least 30s", current, lp.offeredCurrent)
					}
					lp.offeredCurrent = current
					lp.bus.Publish(evChargeCurrent, lp.offeredCurrent)
				}
			} else if !loadpoint.AcceptableError(err) {
				return fmt.Errorf("charger get max current: %w", err)
			}
		}

		// use measured phase currents as fallback if charger does not provide max current or does not currently relay from vehicle (TWC3)
		if !isCg || errors.Is(err, api.ErrNotAvailable) {
			// validate if current too high by more than 1A (https://github.com/evcc-io/evcc/issues/14731)
			if current := lp.GetMaxPhaseCurrent(); current > lp.offeredCurrent+1.0 {
				if shouldBeConsistent && !lp.chargerHasFeature(api.Heating) {
					lp.log.WARN.Printf("charger logic error: current mismatch (got %.3gA measured, expected %.3gA) - make sure your interval is at least 30s", current, lp.offeredCurrent)
				}
				lp.offeredCurrent = current
				lp.bus.Publish(evChargeCurrent, lp.offeredCurrent)
			}
		}

		// sync phases
		if shouldBeConsistent {
			if err := lp.syncChargerPhases(false); err != nil {
				return err
			}
		}

	case enabled == lp.enabled:
		// sync disabled state, adopt phases so the next enable switches them
		// fixed phases would be switched back right away, see scalePhasesRequired
		if lp.phasesConfigured == 0 && lp.phaseSwitchCompleted() {
			if err := lp.syncChargerPhases(true); err != nil {
				lp.log.ERROR.Println(err)
			}
		}

	case !enabled && !lp.phaseSwitchCompleted():
		// some chargers (i.E. Easee in some configurations) disable themselves to be able to switch phases
		// -> enable charger
		if err := lp.charger.Enable(true); err != nil {
			return fmt.Errorf("charger enable: %w", err)
		}

	case shouldBeConsistent && (enabled || lp.connected()):
		// ignore disabled state if vehicle was disconnected (!lp.enabled && !lp.connected)
		lp.log.WARN.Printf("charger out of sync: expected %vd, got %vd", status[lp.enabled], status[enabled])
	}

	return nil
}

// coarseCurrent returns true if charger or vehicle require full amp steps
func (lp *Loadpoint) coarseCurrent() bool {
	return !api.HasCap[api.ChargerEx](lp.charger) || lp.vehicleHasFeature(api.CoarseCurrent)
}

// roundedCurrent rounds current down to full amps if charger or vehicle require it
func (lp *Loadpoint) roundedCurrent(current float64) float64 {
	// full amps only?
	if lp.coarseCurrent() {
		current = math.Trunc(current)
	}
	return current
}

// actualMaxChargeCurrent returns the maximum of all phase currents.
// If currents not measured falls back to offered current.
func (lp *Loadpoint) actualMaxChargeCurrent() float64 {
	// the charger may start drawing its offer any time, keep it reserved
	if lp.chargeCurrents == nil {
		return lp.offeredCurrent
	}
	current := max(lp.chargeCurrents[0], lp.chargeCurrents[1], lp.chargeCurrents[2])
	// measurements drop to ~0 while phases switch, reserve the offered current
	if lp.enabled && !lp.phaseSwitchCompleted() {
		current = max(current, lp.offeredCurrent)
	}
	return current
}

// setLimit applies charger current limits and enables/disables accordingly
func (lp *Loadpoint) setLimit(current float64) error {
	current = lp.roundedCurrent(current)

	// apply circuit limits
	if lp.circuit != nil {
		currentLimit := lp.circuit.ValidateCurrent(lp.actualMaxChargeCurrent(), current)

		activePhases := lp.ActivePhases()
		requestedPower := grid.CurrentToPower(current, activePhases)
		powerLimit := lp.circuit.ValidatePower(lp.chargePower, requestedPower)

		// avoid float round trip through power if the circuit does not cap
		limited := currentLimit
		if powerLimit < requestedPower {
			limited = min(limited, grid.PowerToCurrent(powerLimit, activePhases))
		}
		limited = lp.roundedCurrent(limited)
		if minCurrent := lp.effectiveMinCurrent(); limited < minCurrent && current >= minCurrent {
			// a charging loadpoint measures below its nominal request, so on a full circuit the gap
			// alone would cap it below min current; keep min current unless the circuit is actually over limit
			minPower := grid.CurrentToPower(minCurrent, activePhases)
			if lp.charging() && lp.offeredCurrent >= minCurrent &&
				lp.circuit.ValidateCurrent(minCurrent, minCurrent) >= minCurrent &&
				lp.circuit.ValidatePower(minPower, minPower) >= minPower {
				limited = lp.roundedCurrent(minCurrent)
			} else {
				lp.log.DEBUG.Printf("circuit limit %.3gA below min current %.3gA", limited, minCurrent)
			}
		}
		current = limited
	}

	// https://github.com/evcc-io/evcc/issues/16309
	effMinCurrent := lp.effectiveMinCurrent()
	if effMaxCurrent := lp.effectiveMaxCurrent(); effMinCurrent > effMaxCurrent {
		return fmt.Errorf("invalid config: min current %.3gA exceeds max current %.3gA", effMinCurrent, effMaxCurrent)
	}

	// set current
	if current != lp.offeredCurrent && current >= effMinCurrent {
		var err error
		if charger, ok := api.Cap[api.ChargerEx](lp.charger); ok {
			err = charger.MaxCurrentMillis(current)
		} else {
			err = lp.charger.MaxCurrent(int64(current))
		}

		if err != nil {
			v := lp.GetVehicle()
			if vv, ok := api.Cap[api.Resurrector](v); ok && errors.Is(err, api.ErrAsleep) && !hasFeature(v, api.WakeUpDisabled) {
				// https://github.com/evcc-io/evcc/issues/8254
				// wakeup vehicle
				lp.log.DEBUG.Printf("set charge current limit: waking up vehicle")
				if err := vv.WakeUp(); err != nil {
					return fmt.Errorf("wake-up vehicle: %w", err)
				}
			}

			return fmt.Errorf("set charge current limit %.3gA: %w", current, err)
		}

		lp.log.DEBUG.Printf("set charge current limit: %.3gA", current)
		lp.offeredCurrent = current
		lp.bus.Publish(evChargeCurrent, current)
	}

	// set enabled/disabled
	if enabled := current >= effMinCurrent; enabled != lp.enabled {
		if err := lp.charger.Enable(enabled); err != nil {
			v := lp.GetVehicle()
			if vv, ok := api.Cap[api.Resurrector](v); enabled && ok && errors.Is(err, api.ErrAsleep) && !hasFeature(v, api.WakeUpDisabled) {
				// https://github.com/evcc-io/evcc/issues/8254
				// wakeup vehicle
				lp.log.DEBUG.Printf("charger %s: waking up vehicle", status[enabled])
				if err := vv.WakeUp(); err != nil {
					return fmt.Errorf("wake-up vehicle: %w", err)
				}
			}

			return fmt.Errorf("charger %s: %w", status[enabled], err)
		}

		lp.setAndPublishEnabled(enabled)
		lp.chargerSwitched = lp.clock.Now()

		// ensure we always re-set current when enabling charger
		if !enabled {
			lp.offeredCurrent = 0
		}

		lp.bus.Publish(evChargeCurrent, current)

		// start/stop vehicle wake-up timer
		if enabled {
			lp.bus.Publish(evChargerEnable)
			lp.startWakeUpTimer()
		} else {
			lp.stopWakeUpTimer()
		}
	}

	return nil
}

// keepWithinLimits reduces or stops charging, but does not start or raise it.
// The offer is raised only if below min current, since that would stop charging.
func (lp *Loadpoint) keepWithinLimits() error {
	if !lp.enabled {
		// not charging, i.e. standby power only
		if status := lp.GetStatus(); status == api.StatusA || status == api.StatusB {
			return nil
		}
		// a continuous device draws power in normal operation, i.e. while disabled
		if lp.chargePower <= standbyPower || !lp.shouldBeConsistent() || lp.chargerHasFeature(api.Continuous) {
			return nil
		}
		// drawing power, hence enabled, e.g. before a restart
		lp.enabled = true
	}

	var current float64 // zero disables
	if lp.GetStatus() != api.StatusA && (lp.welcomeActive() || lp.GetMode() != api.ModeOff) {
		current = min(max(lp.offeredCurrent, lp.effectiveMinCurrent()), lp.effectiveMaxCurrent())
	}

	return lp.setLimit(current)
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
	enabled := lp.enabled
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
	return (v != nil && v.Capacity() > 0) && (lp.vehicleHasSoc() || lp.GetSoc() > 0)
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
	return limit > 0 && limit < 100 && lp.GetSoc() >= float64(limit)
}

// minSocNotReached checks if minimum is configured and not reached
func (lp *Loadpoint) minSocNotReached() bool {
	minSoc := lp.effectiveMinSoc()
	if minSoc == 0 {
		return false
	}

	if soc := lp.GetSoc(); soc != 0 {
		active := soc < float64(minSoc)
		if active {
			lp.log.DEBUG.Printf("forced charging at vehicle soc %.0f%% (< %.0f%% min soc)", soc, float64(minSoc))
		}
		return active
	}

	v, estimator := lp.getVehicleAndSocEstimator()
	if v == nil {
		return false
	}

	minEnergy := v.Capacity() * float64(minSoc) * 10 / soc.ChargeEfficiency
	if estimator != nil {
		minEnergy = estimator.VirtualCapacity() * float64(minSoc) / 100
	}
	return minEnergy > 0 && lp.getChargedEnergy() < minEnergy
}

// disableUnlessClimater disables the charger unless climate is active
func (lp *Loadpoint) disableUnlessClimater() error {
	var current float64 // zero disables
	if lp.vehicleClimateActive() {
		current = lp.effectiveMinCurrent()
	}

	return lp.setLimit(current)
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
	lp.bus.Publish(evChargeCurrent, lp.offeredCurrent)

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
	ignore := status == api.StatusB && prevStatus == api.StatusC && !lp.phaseSwitchCompleted()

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

// effectiveCurrent returns the currently effective charging current
func (lp *Loadpoint) effectiveCurrent() float64 {
	if !lp.charging() {
		return 0
	}

	// adjust actual current for vehicles like Zoe where it remains below target
	if lp.chargeCurrents != nil {
		cur := max(lp.chargeCurrents[0], lp.chargeCurrents[1], lp.chargeCurrents[2])
		return min(cur+2.0, lp.offeredCurrent)
	}

	return lp.offeredCurrent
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

// resetPhaseTimer resets the phase switch timer to disabled state
func (lp *Loadpoint) resetPhaseTimer() {
	if lp.phaseTimer.IsZero() {
		return
	}

	lp.phaseTimer = time.Time{}
	lp.publishTimer(phaseTimer, 0, timerInactive)
}

// phaseTimerElapsed starts or continues the phase switch timer for the given action
// and returns true once delay has elapsed. Scaling is immediate while disabled.
func (lp *Loadpoint) phaseTimerElapsed(delay time.Duration, action string) bool {
	if !lp.enabled { // scale immediately before enabling
		lp.phaseTimer = elapsed
	}

	if lp.phaseTimer.IsZero() {
		lp.log.DEBUG.Printf("start phase %s timer", action)
		lp.phaseTimer = lp.clock.Now()
	}

	lp.publishTimer(phaseTimer, delay, action)

	return lp.clock.Since(lp.phaseTimer) >= delay
}

// scalePhasesRequired validates if fixed phase configuration matches enabled phases
func (lp *Loadpoint) scalePhasesRequired() bool {
	return lp.hasPhaseSwitching() && lp.phasesConfigured != 0 && lp.phasesConfigured != lp.GetPhases()
}

// scalePhasesIfAvailable scales if api.PhaseSwitcher is available and allowed
func (lp *Loadpoint) scalePhasesIfAvailable(phases int) error {
	if lp.phasesConfigured != 0 {
		phases = lp.phasesConfigured
	}

	if lp.hasPhaseSwitching() {
		return lp.scalePhases(phases)
	}

	return nil
}

// scalePhases adjusts the number of active phases and returns the appropriate charging current.
// Returns api.ErrNotAvailable if api.PhaseSwitcher is not available.
func (lp *Loadpoint) scalePhases(phases int) error {
	cp, ok := api.Cap[api.PhaseSwitcher](lp.charger)
	if !ok {
		panic("charger does not implement api.PhaseSwitcher")
	}

	if lp.GetPhases() != phases {
		// drop to min current before scaling up so the 1p current is not applied to all phases
		if lp.enabled && phases > 1 {
			if err := lp.setLimit(lp.effectiveMinCurrent()); err != nil {
				return err
			}
		}

		// switch phases
		if err := cp.Phases1p3p(phases); err != nil {
			return fmt.Errorf("switch phases: %w", err)
		}

		lp.log.DEBUG.Printf("switched phases: %dp", phases)

		// prevent premature measurement of active phases
		lp.phasesSwitched = lp.clock.Now()

		// update setting and reset timer
		lp.SetPhases(phases)

		// some vehicles may hang on phase switch
		lp.startWakeUpTimer()
	}

	return nil
}

// circuitAllowsPhases checks if the circuit power limit allows charging at minCurrent on phases
func (lp *Loadpoint) circuitAllowsPhases(phases int, minCurrent float64) bool {
	if lp.circuit == nil {
		return true
	}

	minPower := grid.CurrentToPower(minCurrent, phases)
	powerLimit := lp.circuit.ValidatePower(lp.chargePower, minPower)
	if powerLimit < minPower {
		lp.log.DEBUG.Printf("available circuit power %.0fW < %.0fW min %dp power", powerLimit, minPower, phases)
		return false
	}

	return true
}

// fastCharging scales to 3p if available and sets maximum current
func (lp *Loadpoint) fastCharging() error {
	waiting, err := lp.fastChargingPhases()

	if !waiting {
		lp.resetPhaseTimer()
	}

	if err != nil {
		return errors.Join(err, lp.keepWithinLimits())
	}

	return lp.setLimit(lp.effectiveMaxCurrent())
}

// fastChargingPhases scales to 3p if load management allows and reports whether
// it is waiting for the scale up delay to elapse
func (lp *Loadpoint) fastChargingPhases() (bool, error) {
	if !lp.hasPhaseSwitching() || !lp.phaseSwitchCompleted() {
		return false, nil
	}

	if lp.circuit == nil {
		// ignore api.ErrNotAvailable: the phase switch could not be performed
		// right now, continue with the current phase configuration
		if err := lp.scalePhasesIfAvailable(3); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return false, err
		}
		return false, nil
	}

	targetPhases := 3
	if !lp.circuitAllowsPhases(3, lp.effectiveMinCurrent()) {
		targetPhases = 1
	}

	if lp.phasesConfigured != 0 {
		// user configured fixed phase count overrides automatic switching
		if lp.phasesConfigured == 3 && targetPhases == 1 {
			lp.log.DEBUG.Printf("configured fixed phase count %dp prevents switching to 1p", lp.phasesConfigured)
		}
		targetPhases = lp.phasesConfigured
	}

	// use enabled phases- scalePhases compares against the same value
	phases := lp.GetPhases()

	// unknown phases (charger without api.PhaseGetter after restart): derive from measured phases while
	// charging, more than 1p measured implies 3p enabled. Without measurement establish target immediately.
	if phases == 0 {
		switch measured := lp.GetMeasuredPhases(); {
		case measured == 1:
			phases = 1
		case measured > 1:
			phases = 3
		default:
			if err := lp.scalePhases(targetPhases); err != nil && !errors.Is(err, api.ErrNotAvailable) {
				return false, err
			}
			return false, nil
		}
	}

	// scale down: immediate
	if targetPhases == 1 && phases == 3 {
		if err := lp.scalePhases(1); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return false, err
		}
		return false, nil
	}

	// scale up: delayed and buffered against immediately undoing a scale down.
	// a fixed phase configuration is not subject to load management, hence no buffer.
	if targetPhases == 3 && phases == 1 &&
		(lp.phasesConfigured == 3 || lp.circuitAllowsPhases(3, phaseScaleUpBuffer*lp.effectiveMinCurrent())) {
		if !lp.phaseTimerElapsed(lp.GetEnableDelay(), phaseScale3p) {
			return true, nil
		}

		if err := lp.scalePhases(3); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return false, err
		}
	}

	return false, nil
}

// minCharging scales to 1p if available and sets minimum current
func (lp *Loadpoint) minCharging() error {
	if lp.hasPhaseSwitching() {
		// ignore api.ErrNotAvailable: the phase switch could not be performed
		// right now, continue with the current phase configuration
		if err := lp.scalePhasesIfAvailable(1); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return errors.Join(err, lp.keepWithinLimits())
		}
	}

	return lp.setLimit(lp.effectiveMinCurrent())
}

// pvScalePhases switches phases if necessary and returns number of phases switched to.
// mayDisable indicates that insufficient surplus can stop charging via the pv disable timer.
func (lp *Loadpoint) pvScalePhases(sitePower, batteryPower, minCurrent, maxCurrent float64, mayDisable bool) int {
	phases := lp.GetPhases()

	// observed phase state inconsistency
	// - https://github.com/evcc-io/evcc/issues/1572
	// - https://github.com/evcc-io/evcc/issues/2230
	// - https://github.com/evcc-io/evcc/issues/2613
	measuredPhases := lp.GetMeasuredPhases()
	if phases > 0 && phases < measuredPhases {
		if lp.chargerUpdateCompleted() && lp.phaseSwitchCompleted() {
			lp.log.WARN.Printf("ignoring inconsistent phases: %dp < %dp observed active", phases, measuredPhases)
		}
		lp.ResetMeasuredPhases()
	}

	// a disabled charger switches right before it is enabled, see pvEnablePhases
	if !lp.enabled {
		if !lp.phaseTimer.IsZero() {
			lp.resetPhaseTimer()
		}
		return 0
	}

	var waiting, disable bool
	activePhases := lp.ActivePhases()
	availablePower := lp.chargePower - sitePower
	scalable := activePhases > 1 && lp.phasesConfigured < 3

	if scalable {
		insufficient := sitePower > 0 && grid.PowerToCurrent(availablePower, activePhases) < minCurrent
		if insufficient {
			lp.log.DEBUG.Printf("available power %.0fW < %.0fW min %dp threshold", availablePower, grid.CurrentToPower(minCurrent, activePhases), activePhases)
		}

		// scaling down only helps if 1p is sustainable, otherwise the loadpoint
		// disables once the phase timer elapses. Without a disable to wait
		// for, scaling down is the only way to reduce power (#33208).
		// Climater keep-alive suppresses the disable timer, checked last to avoid vehicle polling.
		min1pPower := grid.CurrentToPower(minCurrent, 1) - lp.pvDisableThreshold(minCurrent, batteryPower, 1)
		// floor the draw at min power when charging like projectPhaseSwitch, so this agrees with the disable check in pvMaxCurrent
		projectedAvailable := availablePower
		if lp.charging() {
			projectedAvailable = max(lp.chargePower, grid.CurrentToPower(minCurrent, activePhases)) - sitePower
		}
		useful := !mayDisable || projectedAvailable >= min1pPower || lp.vehicleClimateActive()
		disable = insufficient && !useful
		if disable {
			lp.log.DEBUG.Printf("available power %.0fW < %.0fW min 1p threshold, disabling instead of scaling down", projectedAvailable, min1pPower)
		}

		// scaling down also frees load management headroom for min power on activePhases
		scalable = insufficient || !lp.circuitAllowsPhases(activePhases, minCurrent)
	}

	// scale down phases. The phase timer keeps running while 3p min is not covered,
	// whether 1p would be sustainable or not, so passing clouds cannot restart it (#34746)
	if scalable {
		if lp.phaseTimerElapsed(lp.GetDisableDelay(), phaseScale1p) {
			if disable {
				lp.elapsePVTimer()
				return 0
			}

			if err := lp.scalePhases(1); err != nil {
				// a charger may report it cannot switch phases right now
				// (api.ErrNotAvailable); assume a failed switch and stay silent
				if !errors.Is(err, api.ErrNotAvailable) {
					lp.log.ERROR.Println(err)
				}
				// switch did not complete - phase count is unchanged
				return phases
			}
			return 1
		}

		waiting = true
	}

	// load management may cap the 1p current far below the theoretical maximum
	if lp.circuit != nil {
		maxCurrent = lp.circuit.ValidateCurrent(lp.actualMaxChargeCurrent(), maxCurrent)
	}

	maxPhases := lp.MaxActivePhases()
	target1pCurrent := grid.PowerToCurrent(availablePower, 1)

	// scaling up is pointless unless load management allows min current and power on maxPhases
	scalable = maxPhases > 1 && phases < maxPhases && target1pCurrent > maxCurrent &&
		maxCurrent >= minCurrent && lp.circuitAllowsPhases(maxPhases, minCurrent)

	// scale up phases
	if targetCurrent := grid.PowerToCurrent(availablePower, maxPhases); targetCurrent >= minCurrent && scalable {
		lp.log.DEBUG.Printf("available power %.0fW > %.0fW min %dp threshold", availablePower, grid.CurrentToPower(minCurrent, maxPhases), maxPhases)

		if lp.phaseTimerElapsed(lp.GetEnableDelay(), phaseScale3p) {
			if err := lp.scalePhases(3); err != nil {
				// a charger may report it cannot switch phases right now
				// (api.ErrNotAvailable); assume a failed switch and stay silent
				if !errors.Is(err, api.ErrNotAvailable) {
					lp.log.ERROR.Println(err)
				}
				// switch did not complete - phase count is unchanged
				return phases
			}
			return 3
		}

		waiting = true
	}

	// reset timer to disabled state
	if !waiting && !lp.phaseTimer.IsZero() {
		lp.resetPhaseTimer()
	}

	return 0
}

// TODO move up to timer functions
func (lp *Loadpoint) publishTimer(name string, delay time.Duration, action string) {
	timer := lp.pvTimer
	if name == phaseTimer {
		timer = lp.phaseTimer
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

// projectPhaseSwitch returns site power and phases after a pending scale down to 1p:
// the loadpoint drops from its current draw, at least min power, to min current on 1p.
// At 1p the phase timer can only be a scale up, which leaves site power as it is.
func (lp *Loadpoint) projectPhaseSwitch(sitePower, minCurrent float64) (float64, int) {
	// a disabled charger starts on 1p unless surplus covers more, see pvEnablePhases
	if !lp.enabled && lp.minActivePhases() == 1 {
		return sitePower, 1
	}

	phases := lp.ActivePhases()
	if lp.hasPhaseSwitching() && !lp.phaseTimer.IsZero() && phases > 1 {
		// site power loses the current draw, at least min power on all phases, and gains 1p min power
		sitePower -= max(lp.chargePower, grid.CurrentToPower(minCurrent, phases)) - grid.CurrentToPower(minCurrent, 1)
		phases = 1
	}
	return sitePower, phases
}

// batteryTolerance returns the power margin covering the battery controller's regulation accuracy
func (lp *Loadpoint) batteryTolerance() float64 {
	return math.Max(100, math.Abs(lp.site.GetResidualPower()))
}

// boostPower returns the additional power that the loadpoint should draw from the battery
func (lp *Loadpoint) boostPower(batteryPower float64) float64 {
	boost := lp.GetBatteryBoost()
	if boost == boostDisabled || boost == boostHold {
		return 0
	}

	// push demand to drain battery (at least 100W)
	delta := lp.batteryTolerance()

	if lp.coarseCurrent() {
		// add effective step power to delta to make sure to step up to the next full amp
		// just using lp.EffectiveStepPower() as delta is not enough because this will result
		// in a too low current when there is a bit remaining grid consumption due to the accuracy
		// of the battery controller
		delta += lp.EffectiveStepPower()
	}

	// bridge the power gap between 1p max and 3p min so pvScalePhases can trigger a scale-up
	if lp.hasPhaseSwitching() && lp.phaseSwitchCompleted() && lp.site.GetBatteryMaxDischargePower() != nil {
		if activePhases, maxPhases := lp.ActivePhases(), lp.MaxActivePhases(); activePhases < maxPhases &&
			lp.circuitAllowsPhases(maxPhases, lp.effectiveMinCurrent()) {
			// max power actually achievable on the active phases
			activeMaxPower := min(lp.EffectiveMaxPower(), grid.CurrentToPower(lp.effectiveMaxCurrent(), activePhases))
			delta += max(0, grid.CurrentToPower(lp.effectiveMinCurrent(), maxPhases)-activeMaxPower)
		}
	}

	// start boosting by setting maximum power
	if boost == boostStart {
		delta = lp.EffectiveMaxPower()

		// expire timers
		if lp.hasPhaseSwitching() {
			lp.phaseTimer = elapsed
		}
		lp.pvTimer = elapsed

		if lp.charging() {
			lp.setBatteryBoost(boostContinue)
		}
	}

	if maxDischargePower := lp.site.GetBatteryMaxDischargePower(); maxDischargePower != nil {
		// limit delta to what the battery can still provide
		delta = min(delta, max(0, *maxDischargePower-batteryPower))
	}

	res := max(0, batteryPower) + delta + lp.site.GetResidualPower()
	lp.log.DEBUG.Printf("pv charge battery boost: %.0fW = -%.0fW battery - %.0fW boost - %.0fW residual", -res, max(0, batteryPower), delta, lp.site.GetResidualPower())

	return res
}

// batterySupported indicates that the home battery holds charging at min current.
// Support ends once the battery is maxed out: the balance it has to cover exceeds
// the pv disable threshold or its discharge limit would be exceeded (issue #32151).
func (lp *Loadpoint) batterySupported(sitePower, batteryPower float64, batteryBuffered, batteryStart bool) bool {
	if !batteryStart {
		// without battery start, only sustain a session already running
		if !batteryBuffered || !lp.charging() {
			return false
		}

		// a session the welcome charge started is not surplus charging the battery should sustain
		if !lp.welcomeUntil.IsZero() {
			return false
		}

		// a continuous device runs on its own: only sustain a session evcc enabled
		if lp.chargerHasFeature(api.Continuous) && !lp.enabled {
			return false
		}
	}

	minCurrent := lp.effectiveMinCurrent()

	// grid import while the battery discharges, net of residual power and controller tolerance
	demand, phases := lp.projectPhaseSwitch(sitePower-batteryPower-lp.site.GetResidualPower()-lp.batteryTolerance(), minCurrent)
	if demand > lp.pvDisableThreshold(minCurrent, batteryPower, phases) {
		lp.log.DEBUG.Printf("battery support: %.0fW grid import", demand)
		return false
	}

	if maxPower := lp.site.GetBatteryMaxDischargePower(); maxPower != nil {
		expected := batteryPower
		if !lp.charging() {
			expected += grid.CurrentToPower(minCurrent, phases)
		}

		if expected > *maxPower {
			lp.log.DEBUG.Printf("battery support: %.0fW exceeds %.0fW max discharge power", expected, *maxPower)
			return false
		}
	}

	// the disable timer only runs while enabled, a disabled loadpoint shares the timer with enable
	if lp.enabled {
		lp.resetPVTimer("disable")
	}

	return true
}

// customThresholds indicates manually configured enable/disable thresholds that take precedence over the solar share
func (lp *Loadpoint) customThresholds() bool {
	return lp.Enable.Threshold != 0 || lp.Disable.Threshold != 0
}

// effectiveSolarShare returns the solar share. Below prioritySoc a discharging battery
// must not cover the non-solar part of the min power, so all of it must be surplus.
func (lp *Loadpoint) effectiveSolarShare(batteryPower float64) float64 {
	belowPrioritySoc := batteryPower > 0 && lp.GetBatteryBoost() == boostDisabled &&
		lp.site.GetBatterySoc() < lp.site.GetPrioritySoc()

	if s := lp.activeSuggestion(); s != nil {
		if share := lp.surplusShare(s); share > 0 && !belowPrioritySoc {
			return share
		}
		return 1
	}
	share := lp.GetSolarShare()
	if share < 1 && belowPrioritySoc {
		return 1
	}
	return share
}

// pvDisableThreshold returns the pv disable switch point, derived from the solar share
// unless custom thresholds are configured. Phases is the number of phases charging is
// expected to continue on, which may differ from the active phases if a scale down is pending.
func (lp *Loadpoint) pvDisableThreshold(minCurrent, batteryPower float64, phases int) float64 {
	if lp.customThresholds() {
		return lp.Disable.Threshold
	}
	// allow grid import for the non-solar part of the min power
	return (1 - lp.effectiveSolarShare(batteryPower)) * grid.CurrentToPower(minCurrent, phases)
}

// pvEnableDecision returns the pv enable switch point and whether charging should start,
// derived from the solar share unless custom thresholds are configured.
// The threshold accounts for the loadpoint's own current, so site power <= threshold is the decision.
func (lp *Loadpoint) pvEnableDecision(effectiveCurrent, minCurrent, sitePower, batteryPower float64, phases int) (float64, bool) {
	threshold := lp.Enable.Threshold
	if !lp.customThresholds() {
		// require the solar share of the min current to come from surplus
		threshold = grid.CurrentToPower(effectiveCurrent-lp.effectiveSolarShare(batteryPower)*minCurrent, phases)
	} else if threshold == 0 {
		threshold = grid.CurrentToPower(effectiveCurrent-minCurrent, phases)
	}
	return threshold, sitePower <= threshold
}

// pvMaxCurrent calculates the maximum target current for smart mode
func (lp *Loadpoint) pvMaxCurrent(sitePower, batteryPower float64, batteryBuffered, batteryStart bool) float64 {
	// read only once to simplify testing
	minCurrent := lp.effectiveMinCurrent()
	maxCurrent := lp.effectiveMaxCurrent()
	alwaysCharge := lp.GetAlwaysCharge().Active()

	// always charge and the battery conditions hold charging at min current, no disable can follow
	battery := lp.GetBatteryBoost() == boostContinue || lp.batterySupported(sitePower, batteryPower, batteryBuffered, batteryStart)
	mayDisable := !alwaysCharge && !battery

	// push demand to drain battery
	sitePower -= lp.boostPower(batteryPower)

	// switch phases up/down
	var scaledTo int
	if lp.hasPhaseSwitching() && lp.phaseSwitchCompleted() {
		scaledTo = lp.pvScalePhases(sitePower, batteryPower, minCurrent, maxCurrent, mayDisable)
	}

	// a disabled charger decides its start on the phases it switches to when enabled
	enablePhases := lp.pvEnablePhases(sitePower, batteryPower, minCurrent, maxCurrent)

	// calculate target charge current from delta power and actual current
	activePhases := lp.ActivePhases()
	if enablePhases > 0 {
		activePhases = min(enablePhases, lp.maxActivePhases())
	}
	effectiveCurrent := lp.effectiveCurrent()
	if scaledTo == 3 {
		// if we did scale, spread the power measured before the switch over the new phase count
		effectiveCurrent = grid.PowerToCurrent(lp.chargePower, lp.maxActivePhases())
	}
	if lp.chargerHasFeature(api.IntegratedDevice) {
		// for slow-acting heating devices, only take actually consumed power into account
		effectiveCurrent = grid.PowerToCurrent(lp.chargePower, activePhases)
	}
	deltaCurrent := grid.PowerToCurrent(-sitePower, activePhases)
	availableCurrent := effectiveCurrent + deltaCurrent
	targetCurrent := max(availableCurrent, 0)

	// surplus confirms a session the welcome charge started
	if targetCurrent >= minCurrent {
		lp.welcomeUntil = time.Time{}
	}

	// with always charge or under special conditions return at least minCurrent
	if (alwaysCharge || battery) && targetCurrent < minCurrent {
		lp.log.DEBUG.Printf("pv charge current: min %.3gA > %.3gA (%.0fW @ %dp, battery: %t)", minCurrent, targetCurrent, sitePower, activePhases, battery)
		// battery support is budgeted for the start phases, always charge starts on any phases
		if !lp.pvEnableScalePhases(enablePhases) && !alwaysCharge {
			return 0
		}
		return minCurrent
	}

	lp.log.DEBUG.Printf("pv charge current: %.3gA = %.3gA + %.3gA (%.0fW @ %dp)", targetCurrent, effectiveCurrent, deltaCurrent, sitePower, activePhases)

	if !alwaysCharge && lp.enabled && targetCurrent < minCurrent {
		projectedSitePower, projectedPhases := lp.projectPhaseSwitch(sitePower, minCurrent)
		// a continuous device consuming less than its min power demand keeps the
		// remainder out of site power, hiding insufficient surplus until it ramps
		// up (#32282). Project the shortfall towards min power into the gate.
		if lp.chargerHasFeature(api.Continuous) {
			projectedSitePower += max(0, grid.CurrentToPower(minCurrent, lp.minActivePhases())-lp.chargePower)
		}

		disableThreshold := lp.pvDisableThreshold(minCurrent, batteryPower, projectedPhases)

		// kick off disable sequence, unless climater keep-alive is holding
		// charging at minCurrent — otherwise the "pausing soon" badge would
		// flash on/off forever while climater is active (issue #29834).
		if projectedSitePower >= disableThreshold && !lp.vehicleClimateActive() {
			lp.log.DEBUG.Printf("projected site power %.0fW >= %.0fW disable threshold", projectedSitePower, disableThreshold)

			if lp.pvTimer.IsZero() {
				lp.log.DEBUG.Printf("pv disable timer start: %v", lp.GetDisableDelay())
				lp.pvTimer = lp.clock.Now()
			}

			lp.publishTimer(pvTimer, lp.GetDisableDelay(), pvDisable)

			elapsed := lp.clock.Since(lp.pvTimer)
			if elapsed >= lp.GetDisableDelay() {
				lp.log.DEBUG.Println("pv disable timer elapsed")

				// reset timer to prevent immediate charger re-enabling
				lp.resetPVTimer()

				return 0
			}

			// suppress duplicate log message after timer started
			if elapsed > time.Second {
				lp.log.DEBUG.Printf("pv disable timer remaining: %v", (lp.GetDisableDelay() - elapsed).Round(time.Second))
			}
		} else {
			// reset timer
			lp.resetPVTimer("disable")
			lp.welcomeUntil = time.Time{}
		}

		// lp.log.DEBUG.Println("pv disable timer: keep enabled")
		return minCurrent
	}

	if !alwaysCharge && !lp.enabled {
		enableThreshold, shouldEnable := lp.pvEnableDecision(effectiveCurrent, minCurrent, sitePower, batteryPower, activePhases)

		// kick off enable sequence
		if shouldEnable {
			lp.log.DEBUG.Printf("site power %.0fW <= %.0fW enable threshold", sitePower, enableThreshold)

			if lp.pvTimer.IsZero() {
				lp.log.DEBUG.Printf("pv enable timer start: %v", lp.GetEnableDelay())
				lp.pvTimer = lp.clock.Now()
			}

			lp.publishTimer(pvTimer, lp.GetEnableDelay(), pvEnable)

			elapsed := lp.clock.Since(lp.pvTimer)
			if elapsed >= lp.GetEnableDelay() {
				// enabling on the wrong phases would draw more than the surplus allows, retry next cycle
				if !lp.pvEnableScalePhases(enablePhases) {
					return 0
				}

				lp.log.DEBUG.Println("pv enable timer elapsed")

				// reset timer to prevent immediate charger re-disabling
				lp.resetPVTimer()

				return minCurrent
			}

			// suppress duplicate log message after timer started
			if elapsed > time.Second {
				lp.log.DEBUG.Printf("pv enable timer remaining: %v", (lp.GetEnableDelay() - elapsed).Round(time.Second))
			}
		} else {
			// reset timer
			lp.resetPVTimer("enable")
		}

		// lp.log.DEBUG.Println("pv enable timer: keep disabled")
		return 0
	}

	// reset timer to disabled state
	lp.resetPVTimer()

	// always charge enables a disabled charger at min current, the next cycle ramps up on the new phases
	if enablePhases > 0 {
		lp.pvEnableScalePhases(enablePhases)
		return minCurrent
	}

	// cap at maximum current
	targetCurrent = min(targetCurrent, maxCurrent)

	return targetCurrent
}

// pvEnablePhases returns the phases a disabled charger switches to before it is enabled,
// or 0 to keep its phases. Like scaling while charging, 3p needs its min current covered
// and 1p capped at max current, 1p is used otherwise.
func (lp *Loadpoint) pvEnablePhases(sitePower, batteryPower, minCurrent, maxCurrent float64) int {
	if lp.enabled || !lp.hasPhaseSwitching() || lp.phasesConfigured != 0 {
		return 0
	}

	maxPhases := lp.MaxActivePhases()
	if maxPhases <= 1 {
		return 0
	}

	// load management may cap the 1p current far below the theoretical maximum
	if lp.circuit != nil {
		maxCurrent = lp.circuit.ValidateCurrent(lp.actualMaxChargeCurrent(), maxCurrent)
	}

	availablePower := lp.chargePower - sitePower
	_, enable := lp.pvEnableDecision(0, minCurrent, sitePower, batteryPower, maxPhases)
	startMax := enable && grid.PowerToCurrent(availablePower, maxPhases) >= minCurrent &&
		maxCurrent >= minCurrent && lp.circuitAllowsPhases(maxPhases, minCurrent)

	switch phases := lp.GetPhases(); {
	case phases == 1 && startMax && grid.PowerToCurrent(availablePower, 1) > maxCurrent:
		return 3
	case phases != 1 && !startMax:
		return 1
	}

	return 0
}

// pvEnableScalePhases switches a disabled charger to the phases it is enabled on and returns if it succeeded
func (lp *Loadpoint) pvEnableScalePhases(phases int) bool {
	if phases == 0 {
		return true
	}

	// the previous switch has not settled yet
	if !lp.phaseSwitchCompleted() {
		return false
	}

	err := lp.scalePhases(phases)
	// a charger may report it cannot switch phases right now (api.ErrNotAvailable)
	if err != nil && !errors.Is(err, api.ErrNotAvailable) {
		lp.log.ERROR.Println(err)
	}

	return err == nil
}

// scalePhasesToSurplus switches a disabled charger to the phases pv charging would start on
func (lp *Loadpoint) scalePhasesToSurplus(sitePower, batteryPower float64) {
	lp.pvEnableScalePhases(lp.pvEnablePhases(sitePower, batteryPower, lp.effectiveMinCurrent(), lp.effectiveMaxCurrent()))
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
		if power < -100 && lp.shouldBeConsistent() {
			lp.log.WARN.Printf("charge power must not be negative: %.0f", power)
		}
	} else {
		lp.log.ERROR.Printf("charge power: %v", err)

		// the last reading may be outdated, assume the offered power
		power = 0
		if lp.charging() {
			power = grid.CurrentToPower(lp.offeredCurrent, lp.ActivePhases())
		}

		lp.Lock()
		lp.chargePower = power
		lp.Unlock()
	}

	// update charge currents
	lp.chargeCurrents = nil

	if phaseMeter, ok := api.Cap[api.PhaseCurrents](lp.chargeMeter); ok {
		if err := backoff.Retry(func() error {
			i1, i2, i3, err := phaseMeter.Currents()
			if err != nil {
				if errors.Is(err, api.ErrNotAvailable) {
					err = backoff.Permanent(err)
				}
				return err
			}

			lp.Lock()
			lp.chargeCurrents = []float64{i1, i2, i3}
			lp.Unlock()

			lp.log.DEBUG.Printf("charge currents: %.3gA", lp.chargeCurrents)
			lp.publish(keys.ChargeCurrents, lp.chargeCurrents)

			return nil
		}, modbus.Backoff()); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			lp.log.ERROR.Printf("charge currents: %v", err)
		}
	}

	return power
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

// phasesFromChargeCurrents uses PhaseCurrents interface to count phases with current >=1A
func (lp *Loadpoint) phasesFromChargeCurrents() {
	if lp.chargeCurrents == nil {
		return
	}

	if lp.charging() && lp.phaseSwitchCompleted() {
		var phases int
		for _, i := range lp.chargeCurrents {
			if i > minActiveCurrent {
				phases++
			}
		}

		// single phase loads in IT grids draw current on two line conductors
		if grid.NoNeutral() && phases == 2 {
			phases = 1
		}

		if phases >= 1 {
			lp.Lock()
			lp.measuredPhases = phases
			// sanity check - we should not assume less active phases than actually measured
			if lp.activePhases() < phases {
				lp.log.WARN.Printf("phase mismatch between %dp measured for %dp vehicle and %dp charger", phases, lp.getVehiclePhases(), lp.phases)
			}
			lp.observedPhases = max(lp.observedPhases, phases)
			lp.Unlock()

			lp.log.DEBUG.Printf("detected active phases: %dp", phases)
			lp.publish(keys.PhasesActive, phases)
		}
	}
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

	if lp.hasPhaseSwitching() {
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
		lp.SetPhases(phases)
	}
}

func (lp *Loadpoint) readChargedEnergy() (float64, error) {
	if lp.chargeRater == nil {
		return 0, api.ErrNotAvailable
	}
	return lp.chargeRater.ChargedEnergy()
}

func (lp *Loadpoint) readChargeDuration() (time.Duration, error) {
	if lp.chargeTimer == nil {
		return 0, api.ErrNotAvailable
	}
	return lp.chargeTimer.ChargeDuration()
}

// publish charged energy and duration
func (lp *Loadpoint) publishChargeProgress() {
	f, err := lp.chargeRater.ChargedEnergy()
	lp.energyCounter.cycle(ptrIf(err == nil, f))

	if err == nil {
		// workaround for Go-E resetting during disconnect, see
		// https://github.com/evcc-io/evcc/issues/5092
		switch session := lp.energyCounter.value(f); {
		case !lp.connected():
			// chargers like go-e keep the last session's energy while disconnected

		case lp.energyCounter.beforeTxn:
			// undefined until the transaction starts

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

	d, err := lp.chargeTimer.ChargeDuration()
	lp.durationCounter.cycle(ptrIf(err == nil, d))

	// chargers like go-e keep the last session's duration while disconnected
	if err == nil && lp.connected() {
		lp.chargeDuration = lp.durationCounter.value(d).Round(time.Second)
	} else if err != nil && !errors.Is(err, api.ErrNotAvailable) {
		lp.log.ERROR.Printf("charge timer: %v", err)
	}

	if lp.durationCounter.beforeTxn {
		lp.chargeDuration = 0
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

		// vehicle changed during the poll, start over with the new one
		if lp.GetVehicle() != v {
			return
		}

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
		gradient := vehicle.Settings(lp.log, v).ChargeGradient()
		prev := gradient.Get()

		// nil soc extrapolates from charged energy while vehicle api is unavailable;
		// don't overwrite a known soc while a freshly created estimator returns 0
		if soc := socEstimator.Soc(socR, lp.GetChargedEnergy()); socR != nil || soc > 0 {
			lp.setSoc(soc)
			lp.log.DEBUG.Printf("vehicle soc (estimator): %.0f%%", soc)
		}

		if gradient.Get() != prev && vehicle.Publish != nil {
			vehicle.Publish()
		}
	} else if socR != nil {
		lp.setSoc(*socR)
	}
	vehicleSoc := lp.GetSoc()
	lp.publish(keys.VehicleSoc, vehicleSoc)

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
	case v != nil && v.Capacity() > 0 && vehicleSoc > 0:
		if lp.charging() && lp.chargePower > 0 {
			d = soc.RemainingChargeDuration(float64(limitSoc), lp.chargePower, vehicleSoc, v.Capacity())
		}
		e = soc.RemainingChargeEnergy(limitSoc, vehicleSoc, v.Capacity())
	}
	lp.SetRemainingDuration(d)
	lp.SetRemainingEnergy(e)

	// trigger message after variables are updated
	lp.bus.Publish(evVehicleSoc, vehicleSoc)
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

func (lp *Loadpoint) shouldBeConsistent() bool {
	return lp.chargerUpdateCompleted() && lp.phaseSwitchCompleted()
}

// chargerUpdateCompleted returns true if enable command should be already processed by the charger (so we can try to sync charger and loadpoint)
func (lp *Loadpoint) chargerUpdateCompleted() bool {
	return lp.clock.Since(lp.chargerSwitched) > chargerSwitchDuration
}

// phaseSwitchCompleted returns true if phase switch command should be already processed by the charger (so we can try to sync charger and loadpoint and are able to measure currents)
func (lp *Loadpoint) phaseSwitchCompleted() bool {
	return lp.clock.Since(lp.phasesSwitched) > phaseSwitchDuration
}

// Update is the main control function. It reevaluates meters and charger state.
// A nil sitePower signals missing grid power, charging is then kept within its limits, but not started.
func (lp *Loadpoint) Update(sitePower *float64, batteryPower float64, consumption, feedin api.Rates, batteryBuffered, batteryStart bool, autarky float64, effPrice, effCo2 *float64, dim *dimState) {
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
	lp.phasesFromChargeCurrents()

	// the source shares are unknown without site power, keep the last ones
	if sitePower != nil {
		lp.energyMetrics.SetEnvironment(autarky, effPrice, effCo2)
	}

	// update ChargeRater here to make sure initial meter update is caught
	lp.bus.Publish(evChargeCurrent, lp.offeredCurrent)
	lp.bus.Publish(evChargePower, lp.chargePower)

	// update progress and soc before status is updated
	lp.publishChargeProgress()
	lp.PublishEffectiveValues()

	// §14a
	if dimmer, ok := api.Cap[api.Dimmer](lp.charger); ok {
		// once the limit is lifted, control resumes even if the device cannot confirm its release
		released := dim != nil && !dim.dimActive(dimmer)
		if released {
			lp.dimApplied = dimState{}
		}

		dimmed, err := dimmer.Dimmed()
		if err != nil {
			if errors.Is(err, api.ErrNotAvailable) {
				goto NO_DIM
			}
			if released {
				lp.log.ERROR.Printf("dimmed: %v", err)
				goto NO_DIM
			}
			// reducing the offer could cancel an applied dim
			if !lp.dimApplied.active {
				err = errors.Join(err, lp.keepWithinLimits())
			}
			lp.log.ERROR.Printf("dimmed: %v", err)
			return
		}
		lp.publish(keys.Dimmed, dimmed)

		if dim != nil {
			active := dim.dimActive(dimmer)

			// re-apply while dimmed if the limit decision changed
			if active != dimmed || active && lp.dimApplied != *dim {
				limit := dim.limit(dimmer)
				if err := dimmer.Dim(active, limit); err != nil {
					if released {
						lp.log.ERROR.Printf("dim: %v", err)
						goto NO_DIM
					}
					if !dimmed {
						err = errors.Join(err, lp.keepWithinLimits())
					}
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
		lp.log.ERROR.Println(errors.Join(err, lp.keepWithinLimits()))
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

	// sync settings with charger
	if err := lp.syncCharger(); err != nil {
		lp.log.ERROR.Println(errors.Join(err, lp.keepWithinLimits()))
		return
	}

	// without grid power there is no surplus to control against
	if sitePower == nil {
		if err := lp.keepWithinLimits(); err != nil {
			lp.log.ERROR.Println(err)
		}

		// the connect event is not repeated, postpone a welcome charge that is not running
		if lp.welcomeActive() && !lp.enabled {
			lp.welcomeUntil = lp.clock.Now().Add(welcomeChargeDuration)
		}
		return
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

	// execute loading strategy
	switch {
	case !lp.connected():
		// always disable charger if not connected
		// https://github.com/evcc-io/evcc/issues/105
		err = lp.setLimit(0)

	case lp.scalePhasesRequired():
		if err = lp.scalePhases(lp.phasesConfigured); errors.Is(err, api.ErrNotAvailable) {
			// the charger cannot switch phases right now (e.g. EEBus charger
			// with an ISO 15118 vehicle). Adopt the configured phase count so
			// the switch is not re-attempted on every cycle (issue #29974).
			lp.SetPhases(lp.phasesConfigured)
			err = nil
		}

		// the welcome charge must not miss its connect cycle on the new phases (#34853)
		if err != nil || !lp.welcomeActive() {
			err = errors.Join(err, lp.keepWithinLimits())
			break
		}
		fallthrough

	// welcome charge takes precedence over mode and limits
	case lp.welcomeActive():
		// start on the phases the surplus allows, unless fast charging follows
		if mode != api.ModeNow && !minSocNotReached && !plannerActive {
			lp.scalePhasesToSurplus(*sitePower, batteryPower)
		}
		err = lp.setLimit(lp.effectiveMinCurrent())

	case mode == api.ModeOff:
		err = lp.setLimit(0)

	// minimum or target charging
	case minSocNotReached || plannerActive:
		err = lp.fastCharging()
		lp.elapsePVTimer() // let PV mode disable immediately afterwards

	// continuing at the next slot's power avoids switching phases for the gap only
	case planGap:
		err = lp.optimizerSetpoint(lp.optimizerPlanPower())
		lp.elapsePVTimer() // let PV mode disable immediately afterwards

	case lp.LimitEnergyReached() && !optimizerPlan:
		lp.log.DEBUG.Printf("limitEnergy reached: %.0fkWh > %0.1fkWh", lp.GetChargedEnergy()/1e3, lp.limitEnergy)
		err = lp.disableUnlessClimater()

	case lp.LimitSocReached() && !optimizerPlan:
		lp.log.DEBUG.Printf("limitSoc reached: %.1f%% >= %d%%", lp.GetSoc(), lp.EffectiveLimitSoc())
		err = lp.disableUnlessClimater()

	// immediate charging- must be placed after limits are evaluated
	case mode == api.ModeNow:
		err = lp.fastCharging()

	case mode == api.ModeSmart:
		// surplus and cheap slots must not use up what late charging is to charge right before the plan time
		if lateChargingHold {
			lp.log.DEBUG.Println("late charging: holding back until the plan requires it")
			err = lp.disableUnlessClimater()
			break
		}

		// optimizer decides start/stop and level, replacing the price limits
		if suggestion != nil {
			if handled, e := lp.optimizerCharging(suggestion); handled {
				err = e
				break
			}
			// (partial) surplus regime or stop: the pv loop below tracks the measured surplus
		}

		// cheap tariff
		if suggestion == nil && smartCostActive {
			rate, _ := consumption.At(time.Now())
			lp.log.DEBUG.Printf("smart consumption active: %.2f", rate.Value)
			err = lp.fastCharging()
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
				err = lp.minCharging()
			} else {
				err = lp.setLimit(0)
			}

			lp.resetPhaseTimer()
			lp.elapsePVTimer() // let PV mode disable immediately afterwards
			break
		}

		// the optimizer plans the home battery- bufferSoc and bufferStartSoc must not
		// keep charging off the battery against its stop (#34606)
		if suggestion != nil {
			batteryBuffered, batteryStart = false, false
		}

		targetCurrent := lp.pvMaxCurrent(*sitePower, batteryPower, batteryBuffered, batteryStart)

		if targetCurrent == 0 && lp.vehicleClimateActive() {
			// climater keep-alive starts on the phases pv charging would start on
			lp.scalePhasesToSurplus(*sitePower, batteryPower)
			targetCurrent = lp.effectiveMinCurrent()
		}

		err = lp.setLimit(targetCurrent)
	}

	// Wake-up checks
	if lp.enabled && lp.status == api.StatusB &&
		// TODO take vehicle api limits into account
		!lp.chargerHasFeature(api.IntegratedDevice) && int(lp.GetSoc()) < lp.EffectiveLimitSoc() {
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
