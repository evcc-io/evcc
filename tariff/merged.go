package tariff

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
)

// Merged combines a primary tariff with a secondary (forecast) tariff.
// Primary rates are used where available, secondary fills gaps after primary ends.
type Merged struct {
	log       *util.Logger
	primary   api.Tariff
	secondary api.Tariff
}

func init() {
	registry.AddCtx("merged", NewMergedFromConfig)
}

func NewMergedFromConfig(ctx context.Context, other map[string]any) (api.Tariff, error) {
	var cc struct {
		Primary, Secondary Typed
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	primary, err := newOrWrapped(ctx, cc.Primary)
	if err != nil {
		return nil, err
	}

	secondary, err := newOrWrapped(ctx, cc.Secondary)
	if err != nil {
		return nil, err
	}

	if pType, sType := primary.Type(), secondary.Type(); !compatibleTariffTypes(pType, sType) {
		return nil, fmt.Errorf("primary and secondary tariff types are not compatible: %v vs %v", pType, sType)
	}

	t := &Merged{
		log:       util.LoggerFromContext(ctx, "merged"),
		primary:   primary,
		secondary: secondary,
	}

	return t, nil
}

// newOrWrapped creates the tariff. If it is unavailable, creation is retried by the wrapper.
func newOrWrapped(ctx context.Context, cc Typed) (api.Tariff, error) {
	t, err := NewFromConfig(ctx, cc.Type, cc.Other)
	if err == nil {
		return t, nil
	}

	// unknown device or invalid config will not recover
	if _, ok := errors.AsType[*util.ConfigError](err); ok || errors.Is(err, config.ErrNotFound) {
		return nil, err
	}

	// the wrapper cannot retry once ctx is done
	if ctx.Err() != nil {
		return nil, err
	}

	util.LoggerFromContext(ctx, "merged").WARN.Printf("tariff not available: %v", err)
	return NewWrapper(ctx, cc.Type, cc.Other, err), nil
}

// compatibleTariffTypes allows merging any price tariffs, other types only with their own kind.
// The type of an unavailable tariff is unknown (0) and cannot be checked.
func compatibleTariffTypes(a, b api.TariffType) bool {
	isPrice := func(t api.TariffType) bool {
		return slices.Contains([]api.TariffType{api.TariffTypePriceStatic, api.TariffTypePriceDynamic, api.TariffTypePriceForecast}, t)
	}
	return a == 0 || b == 0 || a == b || isPrice(a) && isPrice(b)
}

// Rates implements the api.Tariff interface
func (t *Merged) Rates() (api.Rates, error) {
	result, err := t.primary.Rates()
	if err != nil {
		t.log.DEBUG.Printf("primary tariff failed, falling back to secondary: %v", err)
		return t.secondary.Rates()
	}

	secondaryRates, err := t.secondary.Rates()
	if err != nil {
		t.log.DEBUG.Printf("secondary tariff failed, using primary only: %v", err)
		return result, nil
	}

	// If primary is empty, use all secondary rates
	if len(result) == 0 {
		return secondaryRates, nil
	}

	// Find where primary data ends and append secondary rates starting there
	primaryEnd := result[len(result)-1].End
	if idx, found := slices.BinarySearchFunc(secondaryRates, primaryEnd, func(r api.Rate, t time.Time) int {
		return r.Start.Compare(t)
	}); found {
		return append(result, secondaryRates[idx:]...), nil
	}

	t.log.WARN.Printf("secondary tariff does not align gapless with primary, ignoring secondary")
	return result, nil
}

// Type implements the api.Tariff interface
func (t *Merged) Type() api.TariffType {
	// primary type is unknown while unavailable
	if typ := t.primary.Type(); typ != 0 {
		return typ
	}
	return t.secondary.Type()
}
