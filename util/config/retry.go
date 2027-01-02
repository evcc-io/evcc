package config

import (
	"context"
	"os"
	"time"

	"github.com/evcc-io/evcc/util"
)

// RetryInterval is the time between attempts to create a failed device
var RetryInterval = 15 * time.Minute

func init() {
	// shorter interval for e2e tests
	if d, err := time.ParseDuration(os.Getenv("EVCC_DEVICE_RETRY_INTERVAL")); err == nil && d > 0 {
		RetryInterval = d
	}
}

// Retry calls create every RetryInterval until it succeeds or ctx ends
func Retry(ctx context.Context, create func() error) {
	go func() {
		for range util.WaitTicks(ctx, RetryInterval) {
			if create() == nil {
				return
			}
		}
	}()
}

// RetryDevice creates the instance of a failed device every RetryInterval.
// It ends once the device has an instance, is disabled or removed, or ctx ends.
func RetryDevice[T any](ctx context.Context, h Handler[T], dev Device[T], create func(Named) (T, error)) {
	Retry(ctx, func() error {
		cc := dev.Config()

		if d, err := h.ByName(cc.Name); err != nil || d != dev || any(dev.Instance()) != nil {
			return nil
		}
		if c, ok := dev.(ConfigurableDevice[T]); ok && c.Properties().Disable {
			return nil
		}

		instance, err := create(cc)
		if err == nil {
			dev.(interface{ setInstance(T) }).setInstance(instance)
		}

		return err
	})
}
