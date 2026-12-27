package plugin

import (
	"context"
	"errors"
	"fmt"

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
	Input  *Config        // setters write the value read from input instead of the passed value
	Other  map[string]any `mapstructure:",remain" yaml:",inline"`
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

// withInput replaces the value passed to set with the value read from input
func withInput[T any](ctx context.Context, input *Config, getter func(*Config, context.Context) (func() (T, error), error), set func(T) error) (func(T) error, error) {
	if input == nil {
		return set, nil
	}

	get, err := getter(input, ctx)
	if err != nil {
		return nil, fmt.Errorf("input: %w", err)
	}

	return func(T) error {
		v, err := get()
		if err != nil {
			return fmt.Errorf("input: %w", err)
		}
		return set(v)
	}, nil
}

func (c *Config) IntGetter(ctx context.Context) (func() (int64, error), error) {
	prov, err := plugin[IntGetter]("int", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.IntGetter()
}

func (c *Config) FloatGetter(ctx context.Context) (func() (float64, error), error) {
	prov, err := plugin[FloatGetter]("float", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	return prov.FloatGetter()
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

	set, err := prov.IntSetter(param)
	if err != nil {
		return nil, err
	}

	return withInput(ctx, c.Input, (*Config).IntGetter, set)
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

	if set, err = withInput(ctx, c.Input, (*Config).IntGetter, set); err != nil {
		return nil, nil, err
	}

	var keys []int64
	if v, ok := prov.(IntKeysGetter); ok && c.Input == nil {
		if keys, err = v.IntKeys(); err != nil {
			return nil, nil, err
		}
	}

	return set, keys, nil
}

// intKeys returns the keys the config's int setter has a case for, nil if it doesn't switch.
// A config that cannot be constructed is reported when its setter is built, not here.
func (c *Config) intKeys(ctx context.Context) ([]int64, error) {
	if c.Input != nil {
		return nil, nil
	}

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

	set, err := prov.FloatSetter(param)
	if err != nil {
		return nil, err
	}

	return withInput(ctx, c.Input, (*Config).FloatGetter, set)
}

func (c *Config) StringSetter(ctx context.Context, param string) (func(string) error, error) {
	prov, err := plugin[StringSetter]("string", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	set, err := prov.StringSetter(param)
	if err != nil {
		return nil, err
	}

	return withInput(ctx, c.Input, (*Config).StringGetter, set)
}

func (c *Config) BoolSetter(ctx context.Context, param string) (func(bool) error, error) {
	prov, err := plugin[BoolSetter]("bool", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	set, err := prov.BoolSetter(param)
	if err != nil {
		return nil, err
	}

	return withInput(ctx, c.Input, (*Config).BoolGetter, set)
}

func (c *Config) BytesSetter(ctx context.Context, param string) (func([]byte) error, error) {
	prov, err := plugin[BytesSetter]("bytes", ctx, c)
	if prov == nil || err != nil {
		return nil, err
	}

	if c.Input != nil {
		return nil, errors.New("input not supported for type bytes")
	}

	return prov.BytesSetter(param)
}
