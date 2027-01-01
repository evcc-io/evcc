package api

import (
	"fmt"
	"strings"
)

// BatteryGridDischarge defines if the battery may discharge to grid
type BatteryGridDischarge string

const (
	BatteryGridDischargeOff   BatteryGridDischarge = "off"
	BatteryGridDischargeOn    BatteryGridDischarge = "on"
	BatteryGridDischargeSolar BatteryGridDischarge = "solar" // battery is not charged from grid
)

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
