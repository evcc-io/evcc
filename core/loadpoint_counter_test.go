package core

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
)

func TestSessionCounter(t *testing.T) {
	// a reading of an update cycle (published before status changes), connect or charging start
	type step struct {
		read           *float64
		connect, start bool
		want           float64
	}
	r := func(v, want float64) step { return step{read: &v, want: want} }
	unreadable := step{}
	connect := step{connect: true}
	start := step{start: true}

	for _, tc := range []struct {
		name  string
		fresh float64 // reading at connect if no previous cycle is known
		steps []step
	}{
		{"reset at transaction start", 8, []step{
			r(8, 0), r(8, 0), connect, r(8.2, 0), r(0.5, 0.5), start, r(9, 9),
		}},
		{"reset on connect", 0, []step{
			r(8, 0), r(0, 0), connect, r(0, 0), start, r(1.5, 1.5),
		}},
		{"no reset", 8, []step{
			r(8, 0), r(8, 0), connect, r(8, 0), start, r(9, 1),
		}},
		{"charging detected with connect", 8, []step{
			r(8, 0), r(0.25, 0.25), connect, start, r(0.5, 0.5),
		}},
		{"charging detected after connect", 0, []step{
			r(0, 0), r(0, 0), connect, r(0.25, 0), start, r(0.5, 0.5),
		}},
		{"unreadable before connect", 8, []step{
			unreadable, unreadable, connect, r(8, 0), r(0.3, 0.3), start, r(1, 1),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := sessionCounter[float64]{native: true, known: true}
			fresh := func() (float64, error) { return tc.fresh, nil }
			var connected bool

			for i, s := range tc.steps {
				switch {
				case s.connect:
					c.connect(fresh)
					connected = true
				case s.start:
					c.start()
				default:
					c.cycle(s.read)
					if s.read == nil {
						continue
					}
					// the loadpoint ignores readings while disconnected or before the transaction starts
					v := c.value(*s.read)
					if connected {
						if c.beforeTxn {
							v = 0
						}
						assert.Equal(t, s.want, v, "step %d", i)
					}
				}
			}
		})
	}
}

func TestSessionCounterRebase(t *testing.T) {
	failed := func() (float64, error) { return 0, api.ErrTimeout }

	c := sessionCounter[float64]{native: true, known: true}
	c.cycle(new(110.0))
	assert.Equal(t, 110.0, c.value(110))

	// daily session change with an unreadable charger keeps the last reading as offset
	c.rebase(failed)
	assert.Equal(t, 2.0, c.value(112))
}

func TestSessionCounterDuration(t *testing.T) {
	c := sessionCounter[time.Duration]{native: true, known: true}
	c.cycle(new(30 * time.Minute))
	c.cycle(new(30 * time.Minute))
	c.connect(nil)

	assert.Equal(t, time.Duration(0), c.value(30*time.Minute), "previous session")
	assert.Equal(t, 5*time.Minute, c.value(5*time.Minute), "after reset")
	assert.False(t, c.beforeTxn, "reset starts the transaction")
}

func TestSessionCounterNotNative(t *testing.T) {
	c := sessionCounter[float64]{}
	c.cycle(new(8.0))
	c.cycle(new(8.0))
	c.connect(nil)
	assert.Equal(t, 8.0, c.value(8), "loadpoint counter is used as is")
}
