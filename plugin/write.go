package plugin

import (
	"context"
	"fmt"

	"github.com/evcc-io/evcc/util"
)

// writePlugin writes the value read from get to set, ignoring the value passed in
type writePlugin struct {
	ctx      context.Context
	get, set Config
}

func init() {
	registry.AddCtx("write", NewWriteFromConfig)
}

// NewWriteFromConfig creates write provider
func NewWriteFromConfig(ctx context.Context, other map[string]any) (Plugin, error) {
	var cc struct {
		Get, Set Config
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return &writePlugin{ctx: ctx, get: cc.Get, set: cc.Set}, nil
}

// writeSetter fails without writing if get fails
func writeSetter[T any](
	p *writePlugin, param string,
	getter func(*Config, context.Context) (func() (T, error), error),
	setter func(*Config, context.Context, string) (func(T) error, error),
) (func(T) error, error) {
	get, err := getter(&p.get, p.ctx)
	if err != nil {
		return nil, fmt.Errorf("get: %w", err)
	}

	set, err := setter(&p.set, p.ctx, param)
	if err != nil {
		return nil, fmt.Errorf("set: %w", err)
	}

	return func(T) error {
		v, err := get()
		if err != nil {
			return fmt.Errorf("get: %w", err)
		}
		return set(v)
	}, nil
}

var _ IntSetter = (*writePlugin)(nil)

func (p *writePlugin) IntSetter(param string) (func(int64) error, error) {
	return writeSetter(p, param, (*Config).IntGetter, (*Config).IntSetter)
}

var _ FloatSetter = (*writePlugin)(nil)

func (p *writePlugin) FloatSetter(param string) (func(float64) error, error) {
	return writeSetter(p, param, (*Config).FloatGetter, (*Config).FloatSetter)
}

var _ BoolSetter = (*writePlugin)(nil)

func (p *writePlugin) BoolSetter(param string) (func(bool) error, error) {
	return writeSetter(p, param, (*Config).BoolGetter, (*Config).BoolSetter)
}

var _ StringSetter = (*writePlugin)(nil)

func (p *writePlugin) StringSetter(param string) (func(string) error, error) {
	return writeSetter(p, param, (*Config).StringGetter, (*Config).StringSetter)
}
