package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"

	reg "github.com/evcc-io/evcc/util/registry"
)

var registry = reg.New[Plugin]("plugin")

// plugin types
type (
	Plugin  any
	Getters interface {
		StringGetter
		FloatGetter
		IntGetter
		BoolGetter
	}
	StringGetter interface {
		StringGetter() (func() (string, error), error)
	}
	FloatGetter interface {
		FloatGetter() (func() (float64, error), error)
	}
	IntGetter interface {
		IntGetter() (func() (int64, error), error)
	}
	BoolGetter interface {
		BoolGetter() (func() (bool, error), error)
	}
	StringSetter interface {
		StringSetter(param string) (func(string) error, error)
	}
	FloatSetter interface {
		FloatSetter(param string) (func(float64) error, error)
	}
	IntSetter interface {
		IntSetter(param string) (func(int64) error, error)
	}
	IntKeysGetter interface {
		IntKeys() ([]int64, error)
	}
	BoolSetter interface {
		BoolSetter(param string) (func(bool) error, error)
	}
	BytesSetter interface {
		BytesSetter(param string) (func([]byte) error, error)
	}
)

// Config is the general plugin config
type Config struct {
	Source string
	Range  *NumericRange  // optional plausibility bound, any source
	Other  map[string]any `mapstructure:",remain" yaml:",inline"`
}

// NumericRange restricts a numeric getter's result to a plausible range.
// A value outside the range is treated like a failed read. Configure it on the
// actual reading source, not on a caching wrapper such as the default plugin:
// a wrapper that locks in its first successful read would keep returning a
// rejected value forever instead of retrying.
type NumericRange struct {
	Min, Max *float64
}

func (r *NumericRange) validate() error {
	if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
		return fmt.Errorf("range: minimum %.5g exceeds maximum %.5g", *r.Min, *r.Max)
	}
	return nil
}

func (r *NumericRange) check(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("value out of range: %v", v)
	}
	if r.Min != nil && v < *r.Min {
		return fmt.Errorf("value %.5g below minimum %.5g", v, *r.Min)
	}
	if r.Max != nil && v > *r.Max {
		return fmt.Errorf("value %.5g above maximum %.5g", v, *r.Max)
	}
	return nil
}

// checkInt is like check but avoids float64's loss of int64 precision for the
// sentinel values an overflowing conversion commonly produces.
func (r *NumericRange) checkInt(v int64) error {
	if v == math.MinInt64 || v == math.MaxInt64 {
		return fmt.Errorf("value out of range: %d", v)
	}
	return r.check(float64(v))
}

func plugin[T any](typ string, ctx context.Context, config *Config) (T, error) {
	var zero T

	if config == nil {
		return zero, nil
	}

	if config.Source == "" {
		return zero, errors.New("missing plugin source")
	}

	factory, err := registry.Get(config.Source)
	if err != nil {
		return zero, err
	}

	plugin, err := factory(ctx, config.Other)
	if err != nil {
		return zero, err
	}

	prov, ok := plugin.(T)
	if !ok {
		return zero, fmt.Errorf("invalid plugin source for type %s: %s", typ, config.Source)
	}

	return prov, nil
}

func (c *Config) IntGetter(ctx context.Context) (func() (int64, error), error) {
	prov, err := plugin[IntGetter]("int", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	get, err := prov.IntGetter()
	if err != nil || c.Range == nil {
		return get, err
	}

	if err := c.Range.validate(); err != nil {
		return nil, err
	}

	return func() (int64, error) {
		v, err := get()
		if err != nil {
			return 0, err
		}
		if err := c.Range.checkInt(v); err != nil {
			return 0, err
		}
		return v, nil
	}, nil
}

func (c *Config) FloatGetter(ctx context.Context) (func() (float64, error), error) {
	prov, err := plugin[FloatGetter]("float", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	get, err := prov.FloatGetter()
	if err != nil || c.Range == nil {
		return get, err
	}

	if err := c.Range.validate(); err != nil {
		return nil, err
	}

	return func() (float64, error) {
		v, err := get()
		if err != nil {
			return 0, err
		}
		if err := c.Range.check(v); err != nil {
			return 0, err
		}
		return v, nil
	}, nil
}

func (c *Config) StringGetter(ctx context.Context) (func() (string, error), error) {
	prov, err := plugin[StringGetter]("string", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.StringGetter()
}

func (c *Config) BoolGetter(ctx context.Context) (func() (bool, error), error) {
	prov, err := plugin[BoolGetter]("bool", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.BoolGetter()
}

func (c *Config) IntSetter(ctx context.Context, param string) (func(int64) error, error) {
	prov, err := plugin[IntSetter]("int", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.IntSetter(param)
}

// IntSetterKeys returns an int setter together with the keys it has a case for.
// The keys are nil if the setter doesn't switch on its value.
func (c *Config) IntSetterKeys(ctx context.Context, param string) (func(int64) error, []int64, error) {
	prov, err := plugin[IntSetter]("int", ctx, c)
	if prov == nil || err != nil {
		return nil, nil, err
	}

	set, err := prov.IntSetter(param)
	if err != nil {
		return nil, nil, err
	}

	var keys []int64
	if v, ok := prov.(IntKeysGetter); ok {
		if keys, err = v.IntKeys(); err != nil {
			return nil, nil, err
		}
	}

	return set, keys, nil
}

// intKeys returns the keys the config's int setter has a case for, nil if it doesn't switch.
// A config that cannot be constructed is reported when its setter is built, not here.
func (c *Config) intKeys(ctx context.Context) ([]int64, error) {
	prov, err := plugin[IntKeysGetter]("int", ctx, c)
	if prov == nil || err != nil {
		return nil, nil
	}

	return prov.IntKeys()
}

func (c *Config) FloatSetter(ctx context.Context, param string) (func(float642 float64) error, error) {
	prov, err := plugin[FloatSetter]("float", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.FloatSetter(param)
}

func (c *Config) StringSetter(ctx context.Context, param string) (func(string) error, error) {
	prov, err := plugin[StringSetter]("string", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.StringSetter(param)
}

func (c *Config) BoolSetter(ctx context.Context, param string) (func(bool) error, error) {
	prov, err := plugin[BoolSetter]("bool", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.BoolSetter(param)
}

func (c *Config) BytesSetter(ctx context.Context, param string) (func([]byte) error, error) {
	prov, err := plugin[BytesSetter]("bytes", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.BytesSetter(param)
}
