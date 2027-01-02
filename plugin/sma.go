package plugin

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/evcc-io/evcc/plugin/sma"
	"github.com/evcc-io/evcc/util"
	"gitlab.com/bboehmke/sunny"
)

// SMA provider
type SMA struct {
	values func() (map[sunny.ValueID]any, error)
	value  sunny.ValueID
	scale  float64
}

func init() {
	registry.AddCtx("sma", NewSMAFromConfig)
}

// NewSMAFromConfig creates SMA provider
func NewSMAFromConfig(ctx context.Context, other map[string]any) (Plugin, error) {
	cc := struct {
		URI, Password, Interface string
		Serial                   uint32
		Value                    string
		Scale                    float64
	}{
		Password: "0000",
		Scale:    1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	discoverer, err := sma.GetDiscoverer(cc.Interface)
	if err != nil {
		return nil, fmt.Errorf("failed to get discoverer failed: %w", err)
	}

	o := &SMA{
		scale: cc.Scale,
	}
	switch {
	case cc.URI != "":
		// does not change the password of a configured device, an empty password is the default
		password := cmp.Or(cc.Password, "0000")
		o.values = func() (map[sunny.ValueID]any, error) {
			return discoverer.ReadValues(cc.URI, password)
		}

	case cc.Serial > 0:
		device := discoverer.DeviceBySerial(cc.Serial, cc.Password)
		if device == nil {
			return nil, fmt.Errorf("device not found: %d", cc.Serial)
		}
		// keep the shared device polled while the plugin uses it
		device.Run(ctx)
		o.values = device.Values

	default:
		return nil, errors.New("missing uri or serial")
	}

	o.value, err = sunny.ValueIDString(cc.Value)

	return o, err
}

var _ FloatGetter = (*SMA)(nil)

// FloatGetter creates handler for float64
func (p *SMA) FloatGetter() (func() (float64, error), error) {
	return func() (float64, error) {
		values, err := p.values()
		if err != nil {
			return 0, err
		}

		if sunny.GetValueInfo(p.value).Type == "energy" {
			f, err := sma.AsEnergy(values, p.value)
			return f * p.scale, err
		}

		return sma.AsFloat(values[p.value]) * p.scale, nil
	}, nil
}

var _ IntGetter = (*SMA)(nil)

// IntGetter creates handler for int64
func (p *SMA) IntGetter() (func() (int64, error), error) {
	g, err := p.FloatGetter()

	return func() (int64, error) {
		f, err := g()
		if err != nil {
			return 0, err
		}

		return int64(f), nil
	}, err
}
