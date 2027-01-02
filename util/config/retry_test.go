package config

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRetryDevice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &handler[any]{topic: "test"}

		dev := NewStaticDevice[any](Named{Name: "failed"}, nil)
		require.NoError(t, h.Add(dev))

		deleted := NewStaticDevice[any](Named{Name: "deleted"}, nil)
		require.NoError(t, h.Add(deleted))

		var calls, available atomic.Int32
		create := func(cc Named) (any, error) {
			calls.Add(1)
			if available.Load() == 0 {
				return nil, errors.New("unavailable")
			}
			return cc.Name, nil
		}

		disabled := NewConfigurableDevice[any](&Config{ID: 1, Properties: Properties{Disable: true}}, nil)
		require.NoError(t, h.Add(disabled))

		RetryDevice(t.Context(), h, dev, create)
		RetryDevice(t.Context(), h, deleted, create)
		RetryDevice(t.Context(), h, disabled, create)
		require.NoError(t, h.Delete("deleted"))

		// creation has just failed: no immediate retry
		synctest.Wait()
		require.Zero(t, calls.Load())

		time.Sleep(RetryInterval)
		synctest.Wait()
		require.Equal(t, int32(1), calls.Load(), "removed and disabled devices are not retried")
		require.Nil(t, dev.Instance())

		available.Store(1)
		time.Sleep(RetryInterval)
		synctest.Wait()
		require.Equal(t, "failed", dev.Instance())

		// created: no further attempts
		time.Sleep(RetryInterval)
		synctest.Wait()
		require.Equal(t, int32(2), calls.Load())
	})
}
