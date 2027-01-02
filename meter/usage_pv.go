package meter

import (
	"context"
	"errors"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
)

type pvMaxACPower struct {
	MaxACPower float64
}

// var _ api.MaxACPowerGetter = (*pvMaxACPower)(nil)

// Decorator returns the max AC power decorator
func (m *pvMaxACPower) Decorator() func() float64 {
	if m.MaxACPower == 0 {
		return nil
	}
	return func() float64 { return m.MaxACPower }
}

type pvMaxACPowerCtx struct {
	MaxACPower any // static W value or float plugin
}

// var _ api.MaxACPowerGetter = (*pvMaxACPowerCtx)(nil)

// Decorator returns the max AC power decorator. MaxACPower may be a static value or a
// float plugin like the SunSpec nameplate rating. The rating is read until the first valid
// reading and then kept. Zero or unavailable means unknown.
func (m *pvMaxACPowerCtx) Decorator(ctx context.Context) func() float64 {
	log := util.NewLogger("meter")

	get, err := resolveFloatOpt(ctx, m.MaxACPower, true)
	if err != nil {
		// not all devices expose the rating- must not fail configuration
		log.WARN.Printf("maxacpower: %v", err)
		return nil
	}
	if get == nil {
		return nil
	}

	// devices may report the rating only after startup, e.g. OpenDTU hardware info
	get = keep(get, true)
	if _, err := get(); errors.Is(err, api.ErrNotAvailable) {
		return nil
	} else if err != nil {
		log.WARN.Printf("maxacpower: %v, retrying", err)
	}

	return func() float64 {
		v, _ := get()
		return v
	}
}
