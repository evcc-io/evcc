package zendure

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
)

func TestHandler(t *testing.T) {
	conn := &Connection{
		log:    util.NewLogger("test"),
		data:   util.NewMonitor[Data](time.Millisecond),
		serial: "serial",
	}

	{
		// command
		conn.handler(`{"name":"foo"}`)
		_, err := conn.data.Get()
		assert.Error(t, err)
	}
	{
		conn.handler(`{"solarInputPower":113,"sn":"serial"}`)
		res, err := conn.data.Get()
		assert.NoError(t, err)

		assert.Equal(t, Data{SolarInputPower: 113, Sn: "serial"}, res)
	}
	{
		conn.handler(`{"solarInputPower":125,"sn":"serial"}`)
		res, err := conn.data.Get()
		assert.NoError(t, err)

		assert.Equal(t, Data{SolarInputPower: 125, Sn: "serial"}, res)
	}
	{
		// zero replaces the previous value, missing values are kept
		conn.handler(`{"electricLevel":50,"sn":"serial"}`)
		conn.handler(`{"solarInputPower":0,"sn":"serial"}`)
		res, err := conn.data.Get()
		assert.NoError(t, err)

		assert.Equal(t, Data{ElectricLevel: 50, Sn: "serial"}, res)
	}
}

func TestConnectionClosedWithLastUser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var closed int
		conn := &Connection{
			log:   util.NewLogger("test"),
			close: func() error { closed++; return nil },
		}

		key := t.Name()
		connections[key] = conn

		ctx1, cancel1 := context.WithCancel(t.Context())
		ctx2, cancel2 := context.WithCancel(t.Context())
		conn.use(ctx1, key)
		conn.use(ctx2, key)

		cancel1()
		synctest.Wait()
		assert.Zero(t, closed, "still in use")
		assert.Contains(t, connections, key)

		cancel2()
		synctest.Wait()
		assert.Equal(t, 1, closed)
		assert.NotContains(t, connections, key)
	})
}
