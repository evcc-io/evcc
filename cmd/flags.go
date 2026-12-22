package cmd

import (
	"os"
	"strconv"
	"strings"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/samber/lo"
	"github.com/spf13/cobra"
)

const (
	flagHeaders            = "log-headers"
	flagHeadersDescription = "Log headers"

	flagDemoMode            = "demo"
	flagDemoModeDescription = "Enter demo mode. Disables auth, config ui and restart"

	flagIgnoreDatabase            = "ignore-db"
	flagIgnoreDatabaseDescription = "Run command ignoring service database"

	flagTemplate            = "template"
	flagTemplateDescription = "Add custom template file (debug only)"
	flagTemplateType        = "template-type"

	flagDisableAuth            = "disable-auth"
	flagDisableAuthDescription = "Disable authentication (dangerous)"

	flagDisableOnboarding            = "disable-onboarding"
	flagDisableOnboardingDescription = "Skip the setup wizard and checklist"

	flagDisableEEBus            = "disable-eebus"
	flagDisableEEBusDescription = "Disable EEBus service (env EVCC_DISABLE_EEBUS)"

	flagDisableOcpp            = "disable-ocpp"
	flagDisableOcppDescription = "Disable OCPP service (env EVCC_DISABLE_OCPP)"

	flagDisableSemp            = "disable-semp"
	flagDisableSempDescription = "Disable SEMP server for SMA Home Manager (env EVCC_DISABLE_SEMP)"

	flagCustomCss            = "custom-css"
	flagCustomCssDescription = "Additional user-defined CSS file for custom styling. No compatibility guarantees."

	flagCustomLogoLight            = "custom-logo-light"
	flagCustomLogoLightDescription = "Custom light-mode logo file (svg, png) replacing the evcc logo in the UI. Requires custom-logo-dark."

	flagCustomLogoDark            = "custom-logo-dark"
	flagCustomLogoDarkDescription = "Custom dark-mode logo file (svg, png) replacing the evcc logo in the UI. Requires custom-logo-light."

	flagCustomIcon            = "custom-icon"
	flagCustomIconDescription = "Custom app icon file (png, square, 512x512 recommended) used for browser tab, home screen and app install."

	flagCustomBrand            = "custom-brand"
	flagCustomBrandDescription = "Custom brand name shown in the UI"

	flagCustomWebsite            = "custom-website"
	flagCustomWebsiteDescription = "Custom website URL shown in the UI"

	flagCustomEmail            = "custom-email"
	flagCustomEmailDescription = "Support email address shown in the UI"

	flagCustomPhone            = "custom-phone"
	flagCustomPhoneDescription = "Support phone number shown in the UI"

	flagCustomTheme            = "custom-theme"
	flagCustomThemeDescription = "Default UI theme (auto, light, dark). Users can override in the UI."

	flagCustomExtPort            = "custom-ext-port"
	flagCustomExtPortDescription = "Port of a local web service proxied at /ext/, also via remote access. The service is reached via HTTP on 127.0.0.1 and shares the evcc origin: it receives the logged-in user's session, and its cookies and headers apply to the whole origin. Only use trusted services, their login must be cookie or form based."

	flagCustomExtTitle            = "custom-ext-title"
	flagCustomExtTitleDescription = "Title of the more menu entry linking to the custom-ext-port service"

	flagBatteryMode                = "battery-mode"
	flagBatteryModeDescription     = "Set battery mode (normal, holddischarge, charge, holdcharge, discharge)"
	flagBatteryModeWait            = "battery-mode-wait"
	flagBatteryModeWaitDescription = "Wait given duration during which potential watchdogs are active"

	flagCurrent            = "current"
	flagCurrentDescription = "Set maximum current"

	flagPhases            = "phases"
	flagPhasesDescription = "Set usable phases (1 or 3)"

	flagCloud            = "cloud"
	flagCloudDescription = "Use cloud service (requires sponsor token)"

	flagReset            = "reset"
	flagResetDescription = "Reset migrated settings"

	flagEnable  = "enable"
	flagDisable = "disable"

	flagDiagnose            = "diagnose"
	flagDiagnoseDescription = "Diagnose"

	flagCurtail            = "curtail"
	flagCurtailDescription = "Curtail feed-in to percent (0-100, only available if supported by device)"

	flagDim            = "dim"
	flagDimDescription = "Dim (0/1 to switch, only available if supported by device)"

	flagWakeup            = "wakeup"
	flagWakeupDescription = "Wake up"

	flagStart            = "start"
	flagStartDescription = "Start charging"

	flagStop            = "stop"
	flagStopDescription = "Stop charging"

	flagRepeat                    = "repeat"
	flagRepeatDescription         = "Repeat until interrupted"
	flagRepeatInterval            = "repeat-interval"
	flagRepeatIntervalDescription = "Interval between repetitions"

	flagHeartbeat            = "heartbeat"
	flagHeartbeatDescription = "After command, continue running device heartbeats (if any) until interrupted"

	flagTimeout            = "timeout"
	flagTimeoutDescription = "Timeout"

	flagDigits = "digits"
	flagDelay  = "delay"
	flagForce  = "force"
	flagFull   = "full"
)

var flagTemplateTypeDescription = "Custom template type (" + strings.Join(
	lo.Map([]templates.Class{templates.Charger, templates.Meter, templates.Tariff, templates.Vehicle}, func(t templates.Class, _ int) string {
		return t.String()
	}), ", ") + ") (debug only)"

// disabledServices returns the settings keys of all services disabled by flag or environment
func disabledServices() []string {
	res := make([]string, 0)
	for _, s := range []struct {
		key      string
		disabled bool
	}{
		{keys.Ocpp, disableOcpp},
		{keys.Shm, disableSemp},
		{keys.EEBus, disableEEBus},
	} {
		if s.disabled {
			res = append(res, s.key)
		}
	}
	return res
}

// envBool returns the boolean value of an environment variable, false if unset or invalid
func envBool(key string) bool {
	res, _ := strconv.ParseBool(os.Getenv(key))
	return res
}

func bind(cmd *cobra.Command, key string, flagName ...string) {
	name := key
	if len(flagName) == 1 {
		name = flagName[0]
	}
	if err := viper.BindPFlag(key, cmd.Flag(name)); err != nil {
		panic(err)
	}
}

func bindP(cmd *cobra.Command, key string, flagName ...string) {
	name := key
	if len(flagName) == 1 {
		name = flagName[0]
	}
	if err := viper.BindPFlag(key, cmd.PersistentFlags().Lookup(name)); err != nil {
		panic(err)
	}
}
