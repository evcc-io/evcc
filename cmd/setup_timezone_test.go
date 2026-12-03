package cmd

import (
	"os"
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigureTimezone(t *testing.T) {
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	// restores the variable after the test
	t.Setenv("TZ", os.Getenv("TZ"))

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	t.Cleanup(func() { _ = settings.Delete(keys.Timezone) })

	configureTimezone()
	assert.Same(t, local, time.Local, "unset")

	settings.SetString(keys.Timezone, "Not/AZone")
	configureTimezone()
	assert.Same(t, local, time.Local, "invalid")
	assert.Empty(t, configuredTimezone(), "invalid")

	settings.SetString(keys.Timezone, "Asia/Kathmandu")
	configureTimezone()
	assert.Equal(t, "Asia/Kathmandu", util.Timezone())
	assert.Equal(t, "Asia/Kathmandu", os.Getenv("TZ"))

	_, offset := time.Now().Zone()
	assert.Equal(t, 5*3600+45*60, offset)
}
