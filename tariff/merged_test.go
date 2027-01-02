package tariff

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestMergedContextDone(t *testing.T) {
	t.Cleanup(func() { retryable.setErr(nil) })
	retryable.setErr(errors.New("unavailable"))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := NewMergedFromConfig(ctx, map[string]any{
		"primary":   map[string]any{"type": "test-retry"},
		"secondary": map[string]any{"type": "test-retry"},
	})
	require.Error(t, err)
}

func TestMergedPrimaryUnavailableAtStartup(t *testing.T) {
	now := time.Now().Truncate(SlotDuration)
	secondaryRates := api.Rates{{Start: now, End: now.Add(SlotDuration), Value: 0.20}}

	t.Cleanup(func() { retryable.setErr(nil) })

	config.Reset()
	t.Cleanup(config.Reset)
	wrapper := NewWrapper(context.Background(), "test-retry", nil, errors.New("unavailable"))
	require.NoError(t, config.Tariffs().Add(config.NewStaticDevice(config.Named{Name: "db:1"}, wrapper)))
	require.NoError(t, config.Tariffs().Add(config.NewStaticDevice[api.Tariff](config.Named{Name: "db:2"}, &mockTariff{
		typ: api.TariffTypePriceForecast, rates: secondaryRates,
	})))

	for name, primary := range map[string]map[string]any{
		"device": {"type": "device", "name": "db:1"},
		"inline": {"type": "test-retry"},
	} {
		t.Run(name, func(t *testing.T) {
			retryable.setErr(errors.New("unavailable"))

			tariff, err := NewMergedFromConfig(context.Background(), map[string]any{
				"primary":   primary,
				"secondary": map[string]any{"type": "device", "name": "db:2"},
			})
			require.NoError(t, err)
			assert.Equal(t, api.TariffTypePriceForecast, tariff.Type())

			rates, err := tariff.Rates()
			require.NoError(t, err)
			assert.Equal(t, secondaryRates, rates)

			// primary is used once available
			retryable.setErr(nil)
			w, ok := tariff.(*Merged).primary.(*Wrapper)
			if !ok {
				w = wrapper.(*Wrapper) // referenced device
			}
			require.NoError(t, w.create())

			rates, err = tariff.Rates()
			require.NoError(t, err)
			require.NotEmpty(t, rates)
			assert.Equal(t, 1.0, rates[0].Value)
		})
	}
}

func TestMergedCompatibleTariffTypes(t *testing.T) {
	assert.True(t, compatibleTariffTypes(0, api.TariffTypeCo2))
	assert.True(t, compatibleTariffTypes(api.TariffTypeCo2, 0))
	assert.True(t, compatibleTariffTypes(api.TariffTypePriceForecast, api.TariffTypePriceStatic))
	assert.True(t, compatibleTariffTypes(api.TariffTypeCo2, api.TariffTypeCo2))
	assert.False(t, compatibleTariffTypes(api.TariffTypeCo2, api.TariffTypePriceForecast))
	assert.False(t, compatibleTariffTypes(api.TariffTypeSolar, api.TariffTypeTemperature))
}
