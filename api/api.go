package api

import (
	"net/url"
	"time"

	"golang.org/x/oauth2"
)

//go:generate go tool mockgen -package api -destination mock.go github.com/evcc-io/evcc/api Charger,ChargeState,CurrentLimiter,PowerLimiter,CurrentGetter,PhaseSwitcher,PhaseGetter,FeatureDescriber,Identifier,Meter,MeterEnergy,MeterReturnEnergy,PhaseCurrents,Vehicle,ConnectionTimer,ChargeRater,Battery,BatteryController,BatterySocLimiter,Circuit,Dimmer,HEMS,Tariff

// Meter provides total active power in W
type Meter interface {
	CurrentPower() (float64, error)
}

// MeterEnergy provides the meter's cumulative energy register in kWh.
// It covers the device's lifetime and must increase monotonically: it is not reset per
// session, OCPP transaction or charge cycle. For a charge meter the loadpoint derives
// the session energy and the session's meter start and stop readings from its differences.
type MeterEnergy interface {
	TotalEnergy() (float64, error)
}

// MeterReturnEnergy provides total returned energy in kWh
type MeterReturnEnergy interface {
	ReturnEnergy() (float64, error)
}

// PhaseCurrents provides per-phase current A
type PhaseCurrents interface {
	Currents() (float64, float64, float64, error)
}

// PhaseVoltages provides per-phase voltage V
type PhaseVoltages interface {
	Voltages() (float64, float64, float64, error)
}

// PhasePowers provides signed per-phase power W
type PhasePowers interface {
	Powers() (float64, float64, float64, error)
}

// Battery provides battery Soc in %
type Battery interface {
	Soc() (float64, error)
}

// BatteryCapacity provides a capacity in kWh
type BatteryCapacity interface {
	Capacity() (float64, error)
}

// BatteryPowerLimiter provides max AC charge- and discharge power in W
type BatteryPowerLimiter interface {
	GetPowerLimits() (charge, discharge float64, err error)
}

// BatterySocLimiter provides min/max battery soc in %
type BatterySocLimiter interface {
	GetSocLimits() (min, max float64, err error)
}

// MaxACPowerGetter provides max AC power in W
type MaxACPowerGetter interface {
	MaxACPower() float64
}

// ChargeState provides current charging status
type ChargeState interface {
	Status() (ChargeStatus, error)
}

type StatusReasoner interface {
	StatusReason() (Reason, error)
}

// CurrentController provides settings charging maximum charging current
type CurrentController interface {
	MaxCurrent(current int64) error
}

// CurrentGetter provides getting charging maximum charging current for validation
type CurrentGetter interface {
	GetMaxCurrent() (float64, error)
}

// BatteryController optionally allows to control home battery (dis)charging behavior
type BatteryController interface {
	BatteryModes() []BatteryMode
	SetBatteryMode(BatteryMode) error
}

// Charger provides current charging status and enable/disable charging
type Charger interface {
	ChargeState
	Enabled() (bool, error)
	Enable(enable bool) error
	CurrentController
}

// ChargerEx provides milli-amp precision charger current control
type ChargerEx interface {
	MaxCurrentMillis(current float64) error
}

// PhaseSwitcher provides 1p3p switching
type PhaseSwitcher interface {
	Phases1p3p(phases int) error
}

type PhaseGetter interface {
	GetPhases() (int, error)
}

// Diagnosis is a helper interface that allows to dump diagnostic data to console
type Diagnosis interface {
	Diagnose()
}

// ChargeTimer provides the charging time of the current session as defined at ChargeRater.
// The charger resets it to zero when the transaction starts, not with the first charging period.
// It then sums all charging periods of the session, excluding pauses. Before the transaction
// starts the value is undefined and ignored.
// Without it, the loadpoint measures the time from charger enable or charging start.
type ChargeTimer interface {
	ChargeDuration() (time.Duration, error)
}

// ConnectionTimer provides current connection duration
type ConnectionTimer interface {
	ConnectionDuration() (time.Duration, error)
}

// ChargeRater provides the energy charged in the current session in kWh.
// A session lasts from vehicle connect to disconnect and comprises at most one transaction.
// The transaction starts with an authorization at the charger (e.g. RFID or app) or on connect
// by autostart (free charging, Plug & Charge). evcc does not start transactions, except via
// OCPP RemoteStartTransaction with the remotestart option as workaround for broken firmware.
// The charger resets the value to zero when the transaction starts, i.e. on authorization or
// already on connect with autostart, not with the first charging period. It keeps increasing
// across charging pauses, must still be readable at disconnect and must not reset within the
// session. Between connect and transaction start, which may coincide, the value is undefined:
// the loadpoint ignores it until the value drops below the one read at connect or charging starts.
// The loadpoint only uses it without a separate charge meter, otherwise it derives the session
// energy from the charge meter's TotalEnergy. At startup the current value is taken as offset.
type ChargeRater interface {
	ChargedEnergy() (float64, error)
}

// Identifier identifies a vehicle and is implemented by the charger.
// A charger may know more than one identity, e.g. an RFID tag and a vehicle id.
type Identifier interface {
	Identify() ([]string, error)
}

// Authorizer authorizes a charging session by supplying RFID credentials
type Authorizer interface {
	Authorize(key string) error
}

// PhaseDescriber returns the number of physically connected phases
// Used for vehicles and to limit switch sockets to 1p only
type PhaseDescriber interface {
	Phases() int
}

// Vehicle represents the EV and it's battery
type Vehicle interface {
	Battery
	IconDescriber
	FeatureDescriber
	PhaseDescriber
	TitleDescriber
	SetTitle(string)
	Capacity() float64 // kWh, static configuration
	Identifiers() []string
	OnIdentified() ActionConfig
}

// VehicleRange provides the vehicles remaining km range
type VehicleRange interface {
	Range() (int64, error)
}

// VehicleClimater provides climatisation data
type VehicleClimater interface {
	Climater() (bool, error)
}

// VehicleOdometer returns the vehicles milage
type VehicleOdometer interface {
	Odometer() (float64, error)
}

// VehiclePosition returns the vehicles position in latitude and longitude
type VehiclePosition interface {
	Position() (float64, float64, error)
}

// CurrentLimiter returns the current limits
type CurrentLimiter interface {
	GetMinMaxCurrent() (float64, float64, error)
}

// PowerLimiter returns the power limits in W
type PowerLimiter interface {
	GetMinMaxPower() (float64, float64, error)
}

// SocLimiter returns the soc limit
type SocLimiter interface {
	GetLimitSoc() (int64, error)
}

// Dimmer provides EnWG §14a dimming
type Dimmer interface {
	Dimmed() (bool, error)
	Dim(dim bool, limit float64) error // limit: residual consumption power in W while dimmed, ignored by devices that cannot enforce it
	DimPower() float64                 // configured residual consumption power in W while dimmed
}

// Curtailer provides EEG §9 curtailment
type Curtailer interface {
	CurtailedPercent() (int, error) // feed-in limit as percent of nominal (0..100, 100 = uncurtailed)
	SetCurtailPercent(int) error    // limit feed-in to the given percent of nominal (0..100, 100 = uncurtailed)
}

// ChargeController allows to start/stop the charging session on the vehicle side
type ChargeController interface {
	ChargeEnable(bool) error
}

// Resurrector provides wakeup calls to the vehicle with an API call or a CP interrupt from the charger
type Resurrector interface {
	WakeUp() error
}

// Tariff is a tariff capable of retrieving tariff rates
type Tariff interface {
	Rates() (Rates, error)
	Type() TariffType
}

// AuthProvider is the ability to provide OAuth authentication through the ui
type AuthProvider interface {
	Login(state string) (string, *oauth2.DeviceAuthResponse, error)
	Logout() error
	HandleCallback(params url.Values) error
	Authenticated() bool
	DisplayName() string
}

// AuthChallenge is user input a login needs that no browser redirect can
// deliver, e.g. a captcha or a code copied from the vendor's login page.
type AuthChallenge struct {
	Kind  string `json:"kind"`            // AuthChallengeCaptcha or AuthChallengeCode
	Image string `json:"image,omitempty"` // data URI shown to the user
	Link  string `json:"link,omitempty"`  // url the user opens to obtain the answer
}

const (
	AuthChallengeCaptcha = "captcha"
	AuthChallengeCode    = "code"
)

// AuthChallenger is implemented by AuthProviders whose login runs server-side
// with stored credentials instead of a redirect or device flow.
type AuthChallenger interface {
	// StartChallenge begins the login. Returns the first challenge, or nil when no user input is needed.
	StartChallenge() (*AuthChallenge, error)
	// SubmitChallenge answers the current challenge. Returns the next challenge, or nil when authenticated.
	SubmitChallenge(answer string) (*AuthChallenge, error)
}

// IconDescriber optionally provides an icon
type IconDescriber interface {
	Icon() string
}

// FeatureDescriber optionally provides a list of supported non-api features
type FeatureDescriber interface {
	Features() []Feature
}

// TitleDescriber optionally provides an title
type TitleDescriber interface {
	GetTitle() string
}

// CircuitMeasurements is the measurements a circuit or load must deliver
type CircuitMeasurements interface {
	GetChargePower() float64
	GetMaxPhaseCurrent() float64
}

// CircuitLoad represents a loadpoint attached to a circuit
type CircuitLoad interface {
	CircuitMeasurements
	GetCircuit() Circuit
}

// Circuit defines the load control domain
type Circuit interface {
	CircuitMeasurements
	GetTitle() string
	SetTitle(string)
	GetParent() Circuit
	RegisterChild(child Circuit)
	SetHEMS(HEMS)
	HasMeter() bool
	GetMaxPower() float64
	EffectiveMaxPower() float64
	GetMaxCurrent() float64
	SetMaxPower(float64)
	SetMaxCurrent(float64)
	Update([]CircuitLoad) error
	ValidateCurrent(old, new float64) float64
	ValidatePower(old, new float64) float64
}

// HEMS exposes the runtime state of the home energy management system.
type HEMS interface {
	SetUpdated(func())
	CurtailedPercent() *int        // allowed feed-in percent of nominal production power (0..100), nil = no statement
	MaxProductionPower() *float64  // nil = limiting undefined, else active limit
	MaxConsumptionPower() *float64 // nil = limiting undefined, else active limit (0 = none)
}

// Redactor is an interface to redact sensitive data
type Redactor interface {
	Redacted() any
}

// Messenger implements message sending
type Messenger interface {
	Send(title, msg string)
}
