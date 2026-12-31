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

// NewConfigurableFromConfig creates a curtailer from config
func NewConfigurableFromConfig(ctx context.Context, other map[string]any) (api.Curtailer, error) {
	cc := struct {
		measurement.Curtailer `mapstructure:",squash"`
		Curtail, Curtailed    any // renamed
	}{}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.Curtail != nil || cc.Curtailed != nil {
		return nil, errors.New("curtail and curtailed have been renamed to curtailpercent and curtailedpercent")
	}

	curtailS, curtailedG, err := cc.Curtailer.Configure(ctx)
	if err != nil {
		return nil, err
	}

	if curtailS == nil {
		return nil, errors.New("missing curtailpercent or curtailpower")
	}

	return implement.Curtailer(
		func() (int, error) {
			percent, err := curtailedG()
			return int(percent), err
		},
		func(percent int) error {
			return curtailS(int64(percent))
		},
	), nil
}
