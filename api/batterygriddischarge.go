package api

import (
	"fmt"
	"slices"
	"strings"
)

// BatteryGridDischarge defines if the battery may discharge to grid
type BatteryGridDischarge string

const (
	BatteryGridDischargeOff   BatteryGridDischarge = "off"
	BatteryGridDischargeOn    BatteryGridDischarge = "on"
	BatteryGridDischargeSolar BatteryGridDischarge = "solar" // battery is not charged from grid
)

// batteryGridDischargeLevels are ordered from least to most permissive
var batteryGridDischargeLevels = []BatteryGridDischarge{BatteryGridDischargeOff, BatteryGridDischargeSolar, BatteryGridDischargeOn}

// BatteryGridDischargeString converts string to BatteryGridDischarge, including the former boolean values
func BatteryGridDischargeString(value string) (BatteryGridDischarge, error) {
	switch v := strings.ToLower(value); v {
	case "false", "0":
		return BatteryGridDischargeOff, nil
	case "true", "1":
		return BatteryGridDischargeOn, nil
	default:
		switch m := BatteryGridDischarge(v); m {
		case BatteryGridDischargeOff, BatteryGridDischargeOn, BatteryGridDischargeSolar:
			return m, nil
		}
		return "", fmt.Errorf("invalid value: %s", value)
	}
}

// Enabled returns if the battery may discharge to grid
func (m BatteryGridDischarge) Enabled() bool {
	return m == BatteryGridDischargeOn || m == BatteryGridDischargeSolar
}

// Exceeds returns if the mode is more permissive than the other mode
func (m BatteryGridDischarge) Exceeds(other BatteryGridDischarge) bool {
	return slices.Index(batteryGridDischargeLevels, m) > slices.Index(batteryGridDischargeLevels, other)
}
