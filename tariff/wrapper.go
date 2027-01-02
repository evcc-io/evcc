package tariff

import (
	"context"
	"fmt"
	"sync"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
)

// Wrapper wraps an api.Tariff that could not be created and retries creating it
type Wrapper struct {
	mu     sync.Mutex
	log    *util.Logger
	ctx    context.Context
	typ    string
	config map[string]any

	tariff api.Tariff
	err    error
}

var _ api.Tariff = (*Wrapper)(nil)

// NewWrapper creates a wrapper for a tariff that could not be created
func NewWrapper(ctx context.Context, typ string, other map[string]any, err error) api.Tariff {
	v := &Wrapper{
		log:    util.NewLogger("tariff"),
		ctx:    ctx,
		typ:    typ,
		config: other,
		err:    err,
	}

	config.Retry(ctx, v.create)

	return v
}

// WrappedConfig indicates a device with wrapped configuration
func (v *Wrapper) WrappedConfig() (string, map[string]any) {
	return v.typ, v.config
}

// instance returns the tariff once created
func (v *Wrapper) instance() (api.Tariff, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.tariff, v.err
}

func (v *Wrapper) create() error {
	ctx, cancel := context.WithCancel(v.ctx)

	t, err := NewFromConfig(ctx, v.typ, v.config)

	// a failed attempt must not leave retries of nested tariffs behind
	defer func() {
		if err != nil {
			cancel()
		}
	}()

	v.mu.Lock()
	defer v.mu.Unlock()

	if err != nil {
		v.err = err
		v.log.WARN.Printf("creating tariff failed: %v", err)
		return err
	}

	v.tariff = t
	v.log.INFO.Printf("tariff available: %s", util.TypeWithTemplateName(v.typ, v.config))

	return nil
}

// Rates implements the api.Tariff interface
func (v *Wrapper) Rates() (api.Rates, error) {
	t, err := v.instance()
	if t != nil {
		return t.Rates()
	}

	return nil, fmt.Errorf("tariff not available: %w", err)
}

// Type implements the api.Tariff interface
func (v *Wrapper) Type() api.TariffType {
	if t, _ := v.instance(); t != nil {
		return t.Type()
	}

	return 0
}
