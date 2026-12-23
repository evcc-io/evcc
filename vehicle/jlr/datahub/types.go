package datahub

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Signal is a single value of the JLR Data Hub stream
type Signal struct {
	Name      string    `json:"signalName"`
	VSS       string    `json:"vssIdentifier"`
	Value     any       `json:"signalValue"`
	Timestamp MilliTime `json:"signalTimestamp"`
	Unit      string    `json:"unit"`
}

// Key returns the signal name without the VSS root
func (s Signal) Key() string {
	if s.Name != "" {
		return s.Name
	}
	return strings.TrimPrefix(s.VSS, "Vehicle.")
}

// MilliTime is a unix timestamp in milliseconds, sent as string or number
type MilliTime struct {
	time.Time
}

// UnmarshalJSON implements json.Unmarshaler
func (t *MilliTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}

	ms, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		// tolerate RFC 3339 timestamps
		ts, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return err
		}
		t.Time = ts
		return nil
	}

	t.Time = time.UnixMilli(ms)
	return nil
}

// ParseSignals decodes a stream payload, which is either a single signal or a list of signals
func ParseSignals(payload []byte) ([]Signal, error) {
	payload = bytes.TrimSpace(payload)

	var res []Signal
	if len(payload) > 0 && payload[0] == '[' {
		if err := json.Unmarshal(payload, &res); err != nil {
			return nil, err
		}
	} else {
		var s Signal
		if err := json.Unmarshal(payload, &s); err != nil {
			return nil, err
		}
		res = []Signal{s}
	}

	return res, nil
}
