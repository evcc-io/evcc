package goodwe

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInverterReleasedWithLastUser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &Server{inverters: make(map[string]*inverter)}

		ctx1, cancel1 := context.WithCancel(t.Context())
		ctx2, cancel2 := context.WithCancel(t.Context())

		mon := m.Inverter(ctx1, "1.2.3.4", time.Second)
		require.Same(t, mon, m.Inverter(ctx2, "1.2.3.4", time.Second))

		cancel1()
		synctest.Wait()
		require.Same(t, mon, m.monitor("1.2.3.4"), "still in use")

		cancel2()
		synctest.Wait()
		require.Nil(t, m.monitor("1.2.3.4"))
	})
}
