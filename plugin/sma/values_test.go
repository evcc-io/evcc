package sma

import (
	"testing"

	"github.com/evcc-io/speedwire"
	"github.com/evcc-io/speedwire/proto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func num(class uint8, value int64) proto.Record {
	return proto.Record{Class: class, Kind: proto.KindU32, Value: value, Valid: true}
}

func TestParseValue(t *testing.T) {
	for _, name := range []string{"ActivePowerMax", "activepowermax", "BatteryCapacity", "GridEnergyImportKWh", "PowerS6", "ApparentEnergyMinusL3", "PowerFactorL2"} {
		_, err := ParseValue(name)
		assert.NoError(t, err, name)
	}

	_, err := ParseValue("foo")
	assert.Error(t, err)
}

func TestValueIsEnergy(t *testing.T) {
	assert.True(t, ActiveEnergyPlus.IsEnergy())
	assert.True(t, PvGenEnergyKWh.IsEnergy())
	assert.True(t, BatteryCapacity.IsEnergy())
	assert.False(t, ActivePowerPlus.IsEnergy())
	assert.False(t, Value("PowerFactor").IsEnergy())
}

func TestRequestsCoverValues(t *testing.T) {
	for _, v := range inverterValues {
		var covered bool
		for _, r := range requests {
			covered = covered || r.object == v.object && r.first <= v.lri && v.lri <= r.last
		}
		assert.True(t, covered, "%s %04X:%04X", v.value, v.object, v.lri)
	}
}

func TestConvertRecords(t *testing.T) {
	res := convertRecords(map[lriKey][]proto.Record{
		{0x5100, 0x263F}: {num(7, 1234)}, // class differs between devices
		{0x5100, 0x46C2}: {{Class: 1, Kind: proto.KindU32}},
		{0x5100, 0x4653}: {num(1, 2000)},
		{0x5100, 0x4650}: {num(1, 9000)}, // alternative
		{0x5100, 0x4651}: {num(1, 3000)}, // alternative only
		{0x5400, 0x2601}: {{Class: 1, Kind: proto.KindU64, Value: 5000, Valid: true}},
		{0x5380, 0x251E}: {num(1, 100), num(2, 200), num(7, 50), {Class: 3, Kind: proto.KindU32}},
		{0x5800, 0x821E}: {{Class: 1, Kind: proto.KindString, Text: "name"}},
		{0x5180, 0x4164}: {{Class: 1, Kind: proto.KindTags}}, // no information
		{0x5800, 0x8220}: {{Class: 1, Kind: proto.KindTags, Tags: []proto.Tag{{ID: 1}, {ID: 2, Active: true}}}},
	})

	assert.Equal(t, map[Value]any{
		ActivePowerPlus:       1234.0,
		CurrentL1:             2.0,
		CurrentL2:             3.0,
		ActiveEnergyPlus:      18e6,
		"ActiveEnergyPlusKWh": 5.0,
		"PowerS1":             100.0,
		"PowerS2":             200.0,
		DcPower:               350.0,
		"DeviceName":          "name",
		"DeviceGridRelay":     16777213.0,
		"DeviceType":          2.0,
	}, res)
}

func TestConvertTelegram(t *testing.T) {
	res := convertTelegram(speedwire.Telegram{EnergyMeter: &proto.EnergyMeter{Values: map[proto.OBIS]uint64{
		0x00010400: 12345,   // 1.4.0
		0x00020800: 3600000, // 2.8.0
		0x00290400: 100,     // 41.4.0
		0x00480400: 230000,  // 72.4.0
		0x00630400: 1,       // unknown
	}}})

	require.Len(t, res, 4)
	assert.InDelta(t, 1234.5, res[ActivePowerPlus], 1e-6)
	assert.Equal(t, 3.6e6, res[ActiveEnergyMinus])
	assert.InDelta(t, 10, res[ActivePowerPlusL2], 1e-6)
	assert.InDelta(t, 230, res[VoltageL3], 1e-6)
}
