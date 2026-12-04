package tariff

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
)

// Merged combines a primary tariff with a secondary (forecast) tariff.
// Primary rates are used where available, secondary fills gaps after primary ends.
// With from set, primary applies until then and secondary afterwards (supplier change).
type Merged struct {
	log       *util.Logger
	primary   api.Tariff
	secondary api.Tariff
	from      time.Time
}

func init() {
	registry.AddCtx("merged", NewMergedFromConfig)
}

func NewMergedFromConfig(ctx context.Context, other map[string]any) (api.Tariff, error) {
	var cc struct {
		Primary, Secondary Typed
		From               any
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	from, err := parseSwitchTime(cc.From)
	if err != nil {
		return nil, err
	}

	primary, err := NewFromConfig(ctx, cc.Primary.Type, cc.Primary.Other)
	if err != nil {
		return nil, err
	}

	secondary, err := NewFromConfig(ctx, cc.Secondary.Type, cc.Secondary.Other)
	if err != nil {
		return nil, err
	}

	if pType, sType := primary.Type(), secondary.Type(); !compatibleTariffTypes(pType, sType) {
		return nil, fmt.Errorf("primary and secondary tariff types are not compatible: %v vs %v", pType, sType)
	}

	t := &Merged{
		log:       util.NewLogger("merged"),
		primary:   primary,
		secondary: secondary,
		from:      from,
	}

	return t, nil
}

// parseSwitchTime parses an RFC3339 timestamp or a local date, aligned to the slot duration
func parseSwitchTime(v any) (time.Time, error) {
	switch v := v.(type) {
	case nil:
		return time.Time{}, nil

	case time.Time:
		// yaml decodes an unquoted date as UTC midnight, the local day is meant
		if h, m, s := v.Clock(); v.Location() == time.UTC && h == 0 && m == 0 && s == 0 {
			y, mo, d := v.Date()
			return time.Date(y, mo, d, 0, 0, 0, 0, time.Local), nil
		}
		return v.Truncate(SlotDuration), nil

	case string:
		if v == "" {
			return time.Time{}, nil
		}

		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t.Truncate(SlotDuration), nil
		}

		if t, err := time.ParseInLocation(time.DateOnly, v, time.Local); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("invalid from: %v, expected date (2006-01-02) or RFC3339 timestamp", v)
}

// compatibleTariffTypes allows merging any price tariffs, other types only with their own kind
func compatibleTariffTypes(a, b api.TariffType) bool {
	isPrice := func(t api.TariffType) bool {
		return slices.Contains([]api.TariffType{api.TariffTypePriceStatic, api.TariffTypePriceDynamic, api.TariffTypePriceForecast}, t)
	}
	return a == b || isPrice(a) && isPrice(b)
}

// Rates implements the api.Tariff interface
func (t *Merged) Rates() (api.Rates, error) {
	if !t.from.IsZero() {
		return t.switchedRates()
	}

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

// switchedRates returns primary rates before and secondary rates from the switch time
func (t *Merged) switchedRates() (api.Rates, error) {
	primaryRates, err := t.primary.Rates()
	if err != nil {
		t.log.DEBUG.Printf("primary tariff failed: %v", err)
	}

	secondaryRates, err2 := t.secondary.Rates()
	if err2 != nil {
		if err != nil {
			return nil, err2
		}
		t.log.DEBUG.Printf("secondary tariff failed: %v", err2)
	}

	var res api.Rates

	for _, r := range primaryRates {
		if r.Start.Before(t.from) {
			if r.End.After(t.from) {
				r.End = t.from
			}
			res = append(res, r)
		}
	}

	// no gap: secondary joins once primary reaches the switch time
	if len(res) > 0 && !res[len(res)-1].End.Equal(t.from) {
		return res, nil
	}

	for _, r := range secondaryRates {
		if r.End.After(t.from) {
			if r.Start.Before(t.from) {
				r.Start = t.from
			}
			res = append(res, r)
		}
	}

	return res, nil
}

// Type implements the api.Tariff interface
func (t *Merged) Type() api.TariffType {
	if !t.from.IsZero() && !time.Now().Before(t.from) {
		return t.secondary.Type()
	}
	return t.primary.Type()
}
