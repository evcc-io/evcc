package failsafe

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testInput is an input with controllable state
func testInput() (*Input, *bool, *error) {
	var (
		val bool
		err error
	)

	return NewInput(util.NewLogger("test"), func() (bool, error) { return val, err }), &val, &err
}

// TestInputUnreadableOnStart verifies that the failsafe applies with the second
// error if the input was never read, and ends with the first reading.
func TestInputUnreadableOnStart(t *testing.T) {
	in, _, readErr := testInput()

	*readErr = errors.New("unreadable")
	for _, want := range []bool{false, true, true} {
		active, err := in.Get()
		assert.ErrorIs(t, err, *readErr)
		assert.Equal(t, want, active)
	}

	*readErr = nil
	active, err := in.Get()
	require.NoError(t, err)
	assert.False(t, active)
}

// TestInputUnreadable verifies that read errors apply the failsafe after the timeout only.
func TestInputUnreadable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, val, readErr := testInput()

		_, err := in.Get()
		require.NoError(t, err)

		*readErr = errors.New("unreadable")

		for range 2 {
			// a long time without reading is no read error
			time.Sleep(2 * Timeout)

			active, err := in.Get()
			assert.Error(t, err)
			assert.False(t, active, "first error")

			time.Sleep(Timeout - time.Second)

			active, err = in.Get()
			assert.Error(t, err)
			assert.False(t, active, "before timeout")

			// a reading in between restarts the timeout
			*readErr = nil
			_, err = in.Get()
			require.NoError(t, err)
			*readErr = errors.New("unreadable")
		}

		_, err = in.Get()
		assert.Error(t, err)
		time.Sleep(Timeout)

		for range 2 {
			active, err := in.Get()
			assert.Error(t, err)
			assert.True(t, active, "after timeout")
			time.Sleep(time.Hour)
		}

		for _, v := range []bool{true, false} {
			*val, *readErr = v, nil
			active, err := in.Get()
			require.NoError(t, err)
			assert.Equal(t, v, active)
		}
	})
}
