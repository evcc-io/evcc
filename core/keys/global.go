package keys

const (
	Interval            = "interval"
	Experimental        = "experimental"
	PasswordConfigured  = "passwordConfigured"
	Sponsor             = "sponsor"
	SponsorToken        = "sponsorToken"
	Network             = "network"
	Mqtt                = "mqtt"
	Influx              = "influx"
	EEBus               = "eebus"
	Hems                = "hems"
	Shm                 = "shm"
	ShmUuid             = "shmUuid" // persisted SEMP UDN, its node is the device serial
	Messaging           = "messaging"
	MessagingEvents     = "messagingEvents"
	ModbusProxy         = "modbusproxy"
	Ocpp                = "ocpp"
	OcppForwarder       = "ocppforwarder"
	OcppReport          = "ocppreport"
	OcppReportState     = "ocppReportState"
	OcppReportEnabled   = "ocppReportEnabled"
	Tariffs             = "tariffs"
	TariffRefs          = "tariffRefs"
	CircuitsConfig      = "circuitsConfig"
	Version             = "version"
	Config              = "config"
	Database            = "database"
	System              = "system"
	Timezone            = "timezone"
	TimezoneConfigured  = "timezoneConfigured"
	Fatal               = "fatal"
	StartupCompleted    = "startupCompleted" // false: starting, true: started
	ApiReady            = "apiReady"         // http handlers are registered
	SetupRequired       = "setupRequired"    // initial setup is required (lp = 0), fresh installation
	Plant               = "plant"
	Telemetry           = "telemetry"
	Optimizer           = "optimizer"
	OptimizerSelfHosted = "optimizerSelfHosted"
	OptimizerAutomatic  = "optimizerAutomatic" // optimizer automatic level: off, battery, full
	Mcp                 = "mcp"
	DemoMode            = "demoMode"
	Remote              = "remote"
	RemoteClients       = "remoteClients"
	RemoteLastSeen      = "remoteLastSeen"
	AuthDisabled        = "authDisabled"
	DisabledServices    = "disabledServices"
	AuthProviders       = "authProviders"
	DeviceColors        = "deviceColors"
	Onboarding          = "onboarding" // setup wizard and checklist state
)
