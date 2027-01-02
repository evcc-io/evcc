package types

import (
	"time"

	"github.com/evcc-io/evcc/api"
)

// Measurement is the device measurements struct
type Measurement struct {
	ID            int         `json:"id,omitempty" influxdb:"-"`
	Name          string      `json:"name,omitempty"`
	Title         string      `json:"title,omitempty"`
	Icon          string      `json:"icon,omitempty"`
	Power         float64     `json:"power"`
	Energy        *float64    `json:"energy,omitempty"`
	ReturnEnergy  *float64    `json:"returnEnergy,omitempty"`
	Powers        []float64   `json:"powers,omitempty"`
	Currents      []float64   `json:"currents,omitempty"`
	Voltages      []float64   `json:"voltages,omitempty"`
	ExcessDCPower float64     `json:"excessdcpower,omitempty"`
	Capacity      *float64    `json:"capacity,omitempty"`
	Soh           *float64    `json:"soh,omitempty"` // battery state of health, already applied to capacity
	Soc           *float64    `json:"soc,omitempty"`
	MinSoc        *float64    `json:"minSoc,omitempty"` // battery soc limits
	MaxSoc        *float64    `json:"maxSoc,omitempty"`
	Efficiency    *float64    `json:"efficiency,omitempty"` // battery round trip efficiency
	Controllable  *bool       `json:"controllable,omitempty"`
	Modes         []string    `json:"modes,omitempty"`
	Suggestion    *Suggestion `json:"suggestion,omitempty"`
}

// Suggestion is the optimizer's advisory action for the current slot
type Suggestion struct {
	// Action is the recommended action for the current slot.
	// home battery: normal|holddischarge|charge|holdcharge; loadpoint/vehicle: charge|stop
	Action           string  `json:"action"`
	Charge           float64 `json:"charge"`           // recommended charge power, W
	Discharge        float64 `json:"discharge"`        // recommended discharge power, W
	Grid             float64 `json:"grid"`             // planned site grid flow, positive means import, W
	BatteryDischarge float64 `json:"batteryDischarge"` // planned home battery discharge feeding the site, W
	BatteryCharge    float64 `json:"batteryCharge"`    // planned home battery charge, W
	// Actionable indicates the suggestion differs from the current operating mode.
	Actionable bool `json:"actionable"`
}

type BatteryForecast struct {
	Highest *BatteryForecastPoint `json:"highest,omitempty"`
	Lowest  *BatteryForecastPoint `json:"lowest,omitempty"`
}

// BatteryForecastPoint describes an extreme SOC point in the battery forecast.
// Limit indicates whether the configured SMax (for Highest) or SMin (for Lowest)
// boundary was reached, i.e. the battery becomes fully charged or empty.
type BatteryForecastPoint struct {
	Soc   float64   `json:"soc"`
	Time  time.Time `json:"time"`
	Limit bool      `json:"limit,omitempty"`
}

var _ api.TitleDescriber = (*Measurement)(nil)

// GetTitle implements api.TitleDescriber interface for InfluxDB tagging
func (m Measurement) GetTitle() string {
	return m.Title
}

type BatteryState struct {
	Power        float64          `json:"power"`
	Energy       float64          `json:"energy,omitempty"`
	ReturnEnergy float64          `json:"returnEnergy,omitempty"`
	Capacity     float64          `json:"capacity,omitempty"`
	Soc          float64          `json:"soc"`
	Devices      []Measurement    `json:"devices,omitempty" influxdb:"battery"`
	Forecast     *BatteryForecast `json:"forecast,omitempty"`
	Price        *float64         `json:"price,omitempty"`   // per kWh of the stored energy
	Co2          *float64         `json:"co2,omitempty"`     // g/kWh of the stored energy
	PvShare      *float64         `json:"pvShare,omitempty"` // pv share of the stored energy, 0 to 1
}

// Location is a geographic position in decimal degrees
type Location struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}
