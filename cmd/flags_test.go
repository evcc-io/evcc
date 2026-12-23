package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEnvBool(t *testing.T) {
	const key = "EVCC_TEST_ENV_BOOL"

	for val, want := range map[string]bool{"": false, "true": true, "1": true, "false": false, "0": false, "foo": false} {
		t.Setenv(key, val)
		assert.Equal(t, want, envBool(key), val)
	}
}
