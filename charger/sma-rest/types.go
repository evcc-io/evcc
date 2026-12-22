package smarest

import (
	"encoding/json"
	"math"
)

// SMA EV Charger 22 - json Responses

const (
	MinAcceptedVersion = "1.2.23"
	TimestampFormat    = "2006-01-02T15:04:05.000Z"
)

type ErrUnknownMeasurement struct {
	Measurement string
}

func (e *ErrUnknownMeasurement) Error() string {
	return "unknown measurement: " + e.Measurement
}

// Measurements Data json Response structure
type Measurements struct {
	ChannelId   string `json:"channelId"`
	ComponentId string `json:"componentId"`
	Values      []struct {
		Time  string `json:"time"`
		Value Number `json:"value"`
	} `json:"values"`
}

// Number is a numeric measurement value, NaN for non-numeric values like event texts
type Number float64

// UnmarshalJSON implements the json.Unmarshaler interface
func (n *Number) UnmarshalJSON(b []byte) error {
	// null would decode to 0 without error
	var f *float64
	if err := json.Unmarshal(b, &f); err != nil || f == nil {
		*n = Number(math.NaN())
		return nil
	}
	*n = Number(*f)
	return nil
}

// Parameter Data json Response structure
type Parameters struct {
	ComponentId string      `json:"componentId"`
	Values      []Parameter `json:"values"`
}

// Parameter is a single parameter including its metadata
type Parameter struct {
	ChannelId      string   `json:"channelId"`
	Editable       bool     `json:"editable"`
	PossibleValues []string `json:"possibleValues,omitempty"`
	Min            *float64 `json:"min,omitempty"`
	Max            *float64 `json:"max,omitempty"`
	State          string   `json:"state"`
	Timestamp      string   `json:"timestamp"`
	Value          string   `json:"value"`
}

// Parameter Data json Send structure
type SendParameter struct {
	Values []Value `json:"values"`
}

// part of Parameter Send structure
type Value struct {
	Timestamp string `json:"timestamp"`
	ChannelId string `json:"channelId"`
	Value     string `json:"value"`
}
