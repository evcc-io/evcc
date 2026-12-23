package cmd

import (
	"fmt"

	"github.com/evcc-io/evcc/api/globalconfig"
)

// demoConfig replaces the config file, cmd/demo holds the configuration
func demoConfig(conf *globalconfig.All) error {
	if err := viper.UnmarshalExact(conf); err != nil {
		return fmt.Errorf("failed loading demo config: %w", err)
	}

	// in memory unless requested by flag, ignores the database of the environment
	if cfgDatabase == "" {
		conf.Database.Dsn = ":memory:"
	}

	// parse log levels after reading config
	parseLogLevels()

	return nil
}
