package plugin

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/evcc-io/evcc/plugin/sma"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/speedwire/measurement"
)

// SMA provider
type SMA struct {
	values func() (map[measurement.Value]float64, error)
	value  measurement.Value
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

	value, err := measurement.ParseValue(cc.Value)
	if err != nil {
		return nil, err
	}

	discoverer, err := sma.GetDiscoverer(cc.Interface)
	if err != nil {
		return nil, fmt.Errorf("failed to get discoverer failed: %w", err)
	}

	o := &SMA{
		value: value,
		scale: cc.Scale,
	}
	switch {
	case cc.URI != "":
		// does not change the password of a configured device, an empty password is the default
		password := cmp.Or(cc.Password, "0000")
		o.values = func() (map[measurement.Value]float64, error) {
			return discoverer.ReadValues(cc.URI, password, value)
		}

	case cc.Serial > 0:
		device := discoverer.DeviceBySerial(cc.Serial, cc.Password)
		if device == nil {
			return nil, fmt.Errorf("device not found: %d", cc.Serial)
		}
		// keep the shared device polled while the plugin uses it
		device.Run(ctx)
		o.values = func() (map[measurement.Value]float64, error) {
			return device.ValuesFor(value)
		}

	default:
		return nil, errors.New("missing uri or serial")
	}

	return o, nil
}

var _ FloatGetter = (*SMA)(nil)

// FloatGetter creates handler for float64
func (p *SMA) FloatGetter() (func() (float64, error), error) {
	return func() (float64, error) {
		values, err := p.values()
		if err != nil {
			return 0, err
		}

		// SMA datapoints differ between devices, don't report missing ones as zero
		if _, ok := p.value.Datapoint(); ok || p.value.IsEnergy() {
			f, err := sma.AsEnergy(values, p.value)
			return f * p.scale, err
		}

		return values[p.value] * p.scale, nil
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
