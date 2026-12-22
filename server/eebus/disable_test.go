package eebus

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInstanceDisabled(t *testing.T) {
	oldInstance, oldDisabled := instance, disabled
	t.Cleanup(func() { instance, disabled = oldInstance, oldDisabled })
	instance, disabled = nil, false

	_, err := Instance()
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrDisabled)

	Disable()

	_, err = Instance()
	require.ErrorIs(t, err, ErrDisabled)
}
