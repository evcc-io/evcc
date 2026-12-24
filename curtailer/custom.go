package curtailer

import (
	"context"
	"errors"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/meter/measurement"
	"github.com/evcc-io/evcc/util"
)

func init() {
	registry.AddCtx(api.Custom, NewConfigurableFromConfig)
}

// Curtailer is a configurable curtailment device
type Curtailer struct {
	api.Curtailer
	features []api.Feature
}

var _ api.FeatureDescriber = (*Curtailer)(nil)

// Features implements the api.FeatureDescriber interface
func (c *Curtailer) Features() []api.Feature {
	return c.features
}

// NewConfigurableFromConfig creates a curtailer from config
func NewConfigurableFromConfig(ctx context.Context, other map[string]any) (api.Curtailer, error) {
	cc := struct {
		measurement.Curtailer `mapstructure:",squash"`
		Features              []api.Feature
	}{}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	curtailS, curtailedG, err := cc.Curtailer.Configure(ctx)
	if err != nil {
		return nil, err
	}

	if curtailS == nil {
		return nil, errors.New("missing curtail")
	}

	res := implement.Curtailer(
		func() (int, error) {
			percent, err := curtailedG()
			return int(percent), err
		},
		func(percent int) error {
			return curtailS(int64(percent))
		},
	)

	return &Curtailer{Curtailer: res, features: cc.Features}, nil
}
