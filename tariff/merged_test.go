package tariff

import (
	"context"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

type mockTariff struct {
	rates api.Rates
	err   error
	typ   api.TariffType
}

func (m *mockTariff) Rates() (api.Rates, error) {
	return m.rates, m.err
}

func (m *mockTariff) Type() api.TariffType {
	return m.typ
}

func TestMergedRates(t *testing.T) {
	now := clock.NewMock().Now()

	primaryRates := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.10},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.12},
	}

	secondaryRates := api.Rates{
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.20},     // overlaps with primary
		{Start: now.Add(2 * time.Hour), End: now.Add(3 * time.Hour), Value: 0.22}, // after primary
		{Start: now.Add(3 * time.Hour), End: now.Add(4 * time.Hour), Value: 0.24}, // after primary
	}

	ext := &Merged{
		log:       util.NewLogger("foo"),
		primary:   &mockTariff{rates: primaryRates, typ: api.TariffTypePriceForecast},
		secondary: &mockTariff{rates: secondaryRates, typ: api.TariffTypePriceForecast},
	}

	rates, err := ext.Rates()
	require.NoError(t, err)

	// Should have primary rates plus secondary rates that start at or after primary ends
	expected := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.10},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.12},
		{Start: now.Add(2 * time.Hour), End: now.Add(3 * time.Hour), Value: 0.22},
		{Start: now.Add(3 * time.Hour), End: now.Add(4 * time.Hour), Value: 0.24},
	}

	assert.Equal(t, expected, rates)
}

func TestMergedPrimaryFailure(t *testing.T) {
	now := clock.NewMock().Now()

	secondaryRates := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.20},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.22},
	}

	ext := &Merged{
		log:       util.NewLogger("foo"),
		primary:   &mockTariff{err: assert.AnError, typ: api.TariffTypePriceForecast},
		secondary: &mockTariff{rates: secondaryRates, typ: api.TariffTypePriceForecast},
	}

	rates, err := ext.Rates()
	require.NoError(t, err)
	assert.Equal(t, secondaryRates, rates)
}

func TestMergedSecondaryFailure(t *testing.T) {
	now := clock.NewMock().Now()

	primaryRates := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.10},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.12},
	}

	ext := &Merged{
		log:       util.NewLogger("foo"),
		primary:   &mockTariff{rates: primaryRates, typ: api.TariffTypePriceForecast},
		secondary: &mockTariff{err: assert.AnError, typ: api.TariffTypePriceForecast},
	}

	rates, err := ext.Rates()
	require.NoError(t, err)
	assert.Equal(t, primaryRates, rates)
}

func TestMergedEmptyPrimary(t *testing.T) {
	now := clock.NewMock().Now()

	secondaryRates := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.20},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.22},
	}

	ext := &Merged{
		log:       util.NewLogger("foo"),
		primary:   &mockTariff{rates: api.Rates{}, typ: api.TariffTypePriceForecast},
		secondary: &mockTariff{rates: secondaryRates, typ: api.TariffTypePriceForecast},
	}

	rates, err := ext.Rates()
	require.NoError(t, err)

	// With empty primary, all secondary rates should be included
	assert.Equal(t, secondaryRates, rates)
}

func TestMergedType(t *testing.T) {
	ext := &Merged{
		log:       util.NewLogger("foo"),
		primary:   &mockTariff{typ: api.TariffTypePriceForecast},
		secondary: &mockTariff{typ: api.TariffTypePriceForecast},
	}

	assert.Equal(t, api.TariffTypePriceForecast, ext.Type())
}

func TestMergedBothFail(t *testing.T) {
	ext := &Merged{
		log:       util.NewLogger("foo"),
		primary:   &mockTariff{err: assert.AnError, typ: api.TariffTypePriceForecast},
		secondary: &mockTariff{err: assert.AnError, typ: api.TariffTypePriceForecast},
	}

	rates, err := ext.Rates()
	require.Error(t, err)
	assert.Nil(t, rates)
}

func TestMergedGapBetweenPrimaryAndSecondary(t *testing.T) {
	now := clock.NewMock().Now()

	// Primary ends at hour 2
	primaryRates := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.10},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.12},
	}

	// Secondary starts at hour 4, leaving a gap from hour 2 to hour 4
	secondaryRates := api.Rates{
		{Start: now.Add(4 * time.Hour), End: now.Add(5 * time.Hour), Value: 0.22},
		{Start: now.Add(5 * time.Hour), End: now.Add(6 * time.Hour), Value: 0.24},
	}

	ext := &Merged{
		log:       util.NewLogger("foo"),
		primary:   &mockTariff{rates: primaryRates, typ: api.TariffTypePriceForecast},
		secondary: &mockTariff{rates: secondaryRates, typ: api.TariffTypePriceForecast},
	}

	rates, err := ext.Rates()
	require.NoError(t, err)

	// Secondary should be ignored since it would create a gap
	assert.Equal(t, primaryRates, rates)
}

func TestMergedFromConfigReferences(t *testing.T) {
	// current 15m slots pass NewFromConfig unwrapped
	now := time.Now().Truncate(SlotDuration)

	primary := &mockTariff{typ: api.TariffTypePriceForecast, rates: api.Rates{
		{Start: now, End: now.Add(SlotDuration), Value: 0.10},
	}}
	secondary := &mockTariff{typ: api.TariffTypePriceForecast, rates: api.Rates{
		{Start: now.Add(SlotDuration), End: now.Add(2 * SlotDuration), Value: 0.20},
	}}

	config.Reset()
	t.Cleanup(config.Reset)
	require.NoError(t, config.Tariffs().Add(config.NewStaticDevice[api.Tariff](config.Named{Name: "db:1"}, primary)))
	require.NoError(t, config.Tariffs().Add(config.NewStaticDevice[api.Tariff](config.Named{Name: "db:2"}, secondary)))

	tariff, err := NewMergedFromConfig(context.Background(), map[string]any{
		"primary":   map[string]any{"type": "device", "name": "db:1"},
		"secondary": map[string]any{"type": "device", "name": "db:2"},
	})
	require.NoError(t, err)

	rates, err := tariff.Rates()
	require.NoError(t, err)
	assert.Equal(t, api.Rates{
		{Start: now, End: now.Add(SlotDuration), Value: 0.10},
		{Start: now.Add(SlotDuration), End: now.Add(2 * SlotDuration), Value: 0.20},
	}, rates)

	_, err = NewMergedFromConfig(context.Background(), map[string]any{
		"primary":   map[string]any{"type": "device", "name": "db:1"},
		"secondary": map[string]any{"type": "device", "name": "db:3"},
	})
	assert.ErrorIs(t, err, config.ErrNotFound)
}

func TestMergedSwitch(t *testing.T) {
	now := clock.NewMock().Now()

	primaryRates := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.10},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.12},
		{Start: now.Add(2 * time.Hour), End: now.Add(3 * time.Hour), Value: 0.14},
	}

	secondaryRates := api.Rates{
		{Start: now, End: now.Add(2 * time.Hour), Value: 0.20},
		{Start: now.Add(2 * time.Hour), End: now.Add(4 * time.Hour), Value: 0.22},
	}

	primary := &mockTariff{rates: primaryRates, typ: api.TariffTypePriceForecast}
	secondary := &mockTariff{rates: secondaryRates, typ: api.TariffTypePriceStatic}

	for _, tc := range []struct {
		name     string
		from     time.Time
		expected api.Rates
	}{
		{"switch ahead, slots split", now.Add(90 * time.Minute), api.Rates{
			{Start: now, End: now.Add(time.Hour), Value: 0.10},
			{Start: now.Add(time.Hour), End: now.Add(90 * time.Minute), Value: 0.12},
			{Start: now.Add(90 * time.Minute), End: now.Add(2 * time.Hour), Value: 0.20},
			{Start: now.Add(2 * time.Hour), End: now.Add(4 * time.Hour), Value: 0.22},
		}},
		{"switch after secondary, no fill", now.Add(5 * time.Hour), primaryRates},
		{"primary ends before switch, no gap", now.Add(210 * time.Minute), primaryRates},
		{"switch passed, primary ignored", now.Add(-time.Hour), secondaryRates},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ext := &Merged{log: util.NewLogger("foo"), primary: primary, secondary: secondary, from: tc.from}

			rates, err := ext.Rates()
			require.NoError(t, err)
			assert.Equal(t, tc.expected, rates)
		})
	}
}

func TestMergedSwitchFailure(t *testing.T) {
	now := clock.NewMock().Now()

	rates := api.Rates{
		{Start: now, End: now.Add(time.Hour), Value: 0.10},
		{Start: now.Add(time.Hour), End: now.Add(2 * time.Hour), Value: 0.12},
	}

	ok := &mockTariff{rates: rates, typ: api.TariffTypePriceForecast}
	failed := &mockTariff{err: assert.AnError, typ: api.TariffTypePriceForecast}

	// primary gone after the switch, e.g. contract ended
	ext := &Merged{log: util.NewLogger("foo"), primary: failed, secondary: ok, from: now.Add(time.Hour)}
	res, err := ext.Rates()
	require.NoError(t, err)
	assert.Equal(t, rates[1:], res)

	ext = &Merged{log: util.NewLogger("foo"), primary: ok, secondary: failed, from: now.Add(time.Hour)}
	res, err = ext.Rates()
	require.NoError(t, err)
	assert.Equal(t, rates[:1], res)

	ext = &Merged{log: util.NewLogger("foo"), primary: failed, secondary: failed, from: now.Add(time.Hour)}
	_, err = ext.Rates()
	require.Error(t, err)

	// primary without rates before the switch and secondary gone
	ext = &Merged{log: util.NewLogger("foo"), primary: ok, secondary: failed, from: now.Add(-time.Hour)}
	_, err = ext.Rates()
	require.ErrorIs(t, err, assert.AnError)
}

func TestMergedSwitchType(t *testing.T) {
	forecast := &mockTariff{typ: api.TariffTypePriceForecast}
	static := &mockTariff{typ: api.TariffTypePriceStatic}

	// constant before and after the switch, consumers read the type once at startup
	for _, from := range []time.Time{time.Now().Add(time.Hour), time.Now().Add(-time.Hour)} {
		ext := &Merged{log: util.NewLogger("foo"), primary: forecast, secondary: static, from: from}
		assert.Equal(t, api.TariffTypePriceForecast, ext.Type())

		ext = &Merged{log: util.NewLogger("foo"), primary: static, secondary: forecast, from: from}
		assert.Equal(t, api.TariffTypePriceForecast, ext.Type())
	}

	// without switch date the primary decides
	ext := &Merged{log: util.NewLogger("foo"), primary: static, secondary: forecast}
	assert.Equal(t, api.TariffTypePriceStatic, ext.Type())
}

func TestMergedParseSwitchDate(t *testing.T) {
	from, err := parseSwitchDate(nil)
	require.NoError(t, err)
	assert.True(t, from.IsZero())

	from, err = parseSwitchDate("2026-12-18")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local), from)

	// unquoted yaml date
	from, err = parseSwitchDate(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local), from)

	for _, v := range []any{"18.12.2026", "2026-12-18T05:00:00+01:00", time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC), 20261218} {
		_, err = parseSwitchDate(v)
		require.Error(t, err, v)
	}
}

func TestMergedCompatibleTariffTypes(t *testing.T) {
	assert.True(t, compatibleTariffTypes(api.TariffTypePriceForecast, api.TariffTypePriceStatic))
	assert.True(t, compatibleTariffTypes(api.TariffTypeCo2, api.TariffTypeCo2))
	assert.False(t, compatibleTariffTypes(api.TariffTypeCo2, api.TariffTypePriceForecast))
	assert.False(t, compatibleTariffTypes(api.TariffTypeSolar, api.TariffTypeTemperature))
}

func TestMergedSwitchFromConfig(t *testing.T) {
	now := time.Now()
	from := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.Local)

	var conf map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(`
primary:
  type: fixed
  price: 0.5
secondary:
  type: fixed
  price: 0.3157
  zones:
    - hours: 00:00-05:00
      price: 0.2157
from: `+from.Format(time.DateOnly)), &conf))

	tariff, err := NewFromConfig(context.Background(), "merged", conf)
	require.NoError(t, err)

	rates, err := tariff.Rates()
	require.NoError(t, err)
	require.NotEmpty(t, rates)

	for i, r := range rates {
		if i > 0 {
			require.Equal(t, rates[i-1].End, r.Start, "gapless")
		}

		switch {
		case r.Start.Before(from):
			assert.Equal(t, 0.5, r.Value, r.Start)
		case r.Start.Hour() < 5:
			assert.Equal(t, 0.2157, r.Value, r.Start)
		default:
			assert.Equal(t, 0.3157, r.Value, r.Start)
		}
	}

	assert.True(t, rates[0].Start.Before(from))
	assert.True(t, rates[len(rates)-1].End.After(from.Add(24*time.Hour)))
}

func TestMergedSwitchTemplate(t *testing.T) {
	instance, err := templates.RenderInstance(templates.Tariff, map[string]any{
		"template":  "merged",
		"primary":   "db:1",
		"secondary": "db:2",
		"from":      "2026-12-18",
	})
	require.NoError(t, err)

	from, err := parseSwitchDate(instance.Other["from"])
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local), from)
}
