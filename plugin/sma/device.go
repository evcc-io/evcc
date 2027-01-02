package sma

import (
	"context"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"gitlab.com/bboehmke/sunny"
)

// Device holds information for a Device and provides interface to get values
type Device struct {
	*sunny.Device

	log      *util.Logger
	values   *util.Monitor[map[sunny.ValueID]any]
	password atomic.Value

	mu     sync.Mutex
	users  int
	cancel context.CancelFunc
}

// SetPassword sets the password for device communication
func (d *Device) SetPassword(password string) {
	d.password.Store(password)
	d.Device.SetPassword(password)
}

// polled returns true if the device is in use and values have been received
func (d *Device) polled() bool {
	d.mu.Lock()
	users := d.users
	d.mu.Unlock()

	if users == 0 {
		return false
	}

	select {
	case <-d.values.Done():
		return true
	default:
		return false
	}
}

// Run starts the receive loop once per device. The loop ends when the last context using the device is done
func (d *Device) Run(ctx context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.users++; d.users == 1 {
		runCtx, cancel := context.WithCancel(context.Background())
		d.cancel = cancel
		go d.run(runCtx)
	}

	context.AfterFunc(ctx, d.release)
}

func (d *Device) release() {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.users--; d.users == 0 {
		d.cancel()
	}
}

func (d *Device) run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := d.UpdateValues(); err != nil {
				d.log.ERROR.Println(err)
			}
		}
	}
}

func (d *Device) UpdateValues() error {
	res, err := d.Device.GetValues()
	if err == nil {
		d.values.SetFunc(func(state map[sunny.ValueID]any) map[sunny.ValueID]any {
			if state == nil {
				return res
			}

			maps.Copy(state, res)
			return state
		})
	}

	return err
}

func (d *Device) Values() (map[sunny.ValueID]any, error) {
	var res map[sunny.ValueID]any
	err := d.values.GetFunc(func(state map[sunny.ValueID]any) {
		res = maps.Clone(state)
	})

	return res, err
}

func AsFloat(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case int32:
		return float64(v)
	case int64:
		return float64(v)
	case uint32:
		return float64(v)
	case uint64:
		return float64(v)
	case nil:
		return 0
	default:
		util.NewLogger("sma").WARN.Printf("unknown value type: %T", value)
		return 0
	}
}

// AsEnergy converts an energy counter, reporting a counter without valid reading as unavailable instead of zero
func AsEnergy(values map[sunny.ValueID]any, id sunny.ValueID) (float64, error) {
	v, ok := values[id]
	if !ok {
		return 0, api.ErrNotAvailable
	}

	return AsFloat(v), nil
}
