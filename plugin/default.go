package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/evcc-io/evcc/util"
)

// ErrNoValue indicates that the device was read but does not provide a usable value
var ErrNoValue = errors.New("no value")

// defaultPlugin provides a configured value, or reads it once from the default source if unset.
// Both must use the same native unit, the source scales its reading accordingly.
// With limit, the configured value is capped at the default reading while that is available.
type defaultPlugin struct {
	limit float64 // configured value to be capped, 0 if not limited

	mu     sync.Mutex
	val    float64
	read   bool
	source func() (float64, error)
}

func init() {
	registry.AddCtx("default", NewDefaultFromConfig)
}

// NewDefaultFromConfig creates default provider
func NewDefaultFromConfig(ctx context.Context, other map[string]any) (Plugin, error) {
	var cc struct {
		Value   string
		Default *Config
		Limit   bool
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	p := new(defaultPlugin)

	if cc.Value != "" {
		val, err := strconv.ParseFloat(cc.Value, 64)
		if err != nil {
			return nil, fmt.Errorf("value: %w", err)
		}
		if !isFinite(val) {
			return nil, fmt.Errorf("invalid value: %v", val)
		}
		if val != 0 {
			if !cc.Limit {
				p.val, p.read = val, true
				return p, nil
			}
			p.limit = val
		}
	}

	if cc.Default == nil {
		return nil, errors.New("missing value or default")
	}

	source, err := cc.Default.FloatGetter(ctx)
	if err != nil {
		return nil, fmt.Errorf("default: %w", err)
	}
	p.source = source

	return p, nil
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

var _ FloatGetter = (*defaultPlugin)(nil)

func (p *defaultPlugin) FloatGetter() (func() (float64, error), error) {
	return p.value, nil
}

// readSource returns a valid, non-zero default reading
func (p *defaultPlugin) readSource() (float64, error) {
	v, err := p.source()
	if err != nil {
		return 0, fmt.Errorf("default: %w", err)
	}
	if !isFinite(v) {
		return 0, fmt.Errorf("default: %w: %v", ErrNoValue, v)
	}
	// zero means unavailable, e.g. a decoded NaN register
	if v == 0 {
		return 0, fmt.Errorf("default: %w", ErrNoValue)
	}
	return v, nil
}

// value returns the configured value or the first valid, non-zero default reading
func (p *defaultPlugin) value() (float64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.read {
		v, err := p.readSource()
		if err != nil {
			if p.limit != 0 {
				// use the configured value, retry reading the limit next time
				return p.limit, nil
			}
			return 0, err
		}
		if p.limit != 0 {
			v = min(v, p.limit)
		}
		p.val, p.read = v, true
	}

	return p.val, nil
}

var _ IntGetter = (*defaultPlugin)(nil)

// IntGetter returns the rounded value, rejecting values outside the int64 range
func (p *defaultPlugin) IntGetter() (func() (int64, error), error) {
	return func() (int64, error) {
		v, err := p.value()
		if err != nil {
			return 0, err
		}

		v = math.Round(v)
		if v < math.MinInt64 || v >= math.MaxInt64 {
			return 0, fmt.Errorf("value out of range: %v", v)
		}

		return int64(v), nil
	}, nil
}
