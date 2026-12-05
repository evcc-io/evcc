package keys

const (
	Aux                   = "aux"
	AuxPower              = "auxPower"
	Circuits              = "circuits"
	Consumers             = "consumers"
	Country               = "country"
	Currency              = "currency"
	Ext                   = "ext"
	GreenShareHome        = "greenShareHome"
	GreenShareLoadpoints  = "greenShareLoadpoints"
	GridConfigured        = "gridConfigured"
	GridConnection        = "gridConnection"
	Grid                  = "grid"
	HistoryUpdated        = "historyUpdated"
	HomePower             = "homePower"
	PrioritySoc           = "prioritySoc"
	Pv                    = "pv"
	PvEnergy              = "pvEnergy"
	PvPower               = "pvPower"
	ResidualPower         = "residualPower"
	SiteTitle             = "siteTitle"
	SmartCostType         = "smartCostType"
	Statistics            = "statistics"
	Forecast              = "forecast"
	TariffCo2             = "tariffCo2"
	TariffCo2Home         = "tariffCo2Home"
	TariffCo2Loadpoints   = "tariffCo2Loadpoints"
	TariffFeedIn          = "tariffFeedIn"
	TariffGrid            = "tariffGrid"
	TariffPriceHome       = "tariffPriceHome"
	TariffPriceLoadpoints = "tariffPriceLoadpoints"
	TariffSolar           = "tariffSolar"
	TariffTemperature     = "tariffTemperature"
	Vehicles              = "vehicles"
	Voltage               = "voltage"

	// meters
	GridMeter      = "gridMeter"
	PvMeters       = "pvMeters"
	BatteryMeters  = "batteryMeters"
	ExtMeters      = "extMeters"
	AuxMeters      = "auxMeters"
	ConsumerMeters = "consumerMeters"

	// curtailment devices
	Curtailers = "curtailers"

	// battery settings
	BatteryDischargeControl    = "batteryDischargeControl"
	BatteryGridChargeLimit     = "batteryGridChargeLimit"
	BatteryGridChargeActive    = "batteryGridChargeActive"
	BatteryGridDischargeLimit  = "batteryGridDischargeLimit"
	BatteryGridDischargeActive = "batteryGridDischargeActive"
	BatteryGridDischarge       = "batteryGridDischarge"
	BufferSoc                  = "bufferSoc"
	BufferStartSoc             = "bufferStartSoc"

	// loadpoint priority sub-ordering
	PriorityStrategy   = "priorityStrategy"   // priority strategy (none, soc, deficit)
	PriorityBasis      = "priorityBasis"      // priority strategy basis (percent, energy)
	PriorityHysteresis = "priorityHysteresis" // priority sub-ordering deadband (soc-% or kWh per basis, 0 = off)

	// grid settings
	GridExportLimit = "gridExportLimit"

	// forecast settings
	SolarAdjusted     = "solarAdjusted"
	ProfilePercentile = "profilePercentile"
	MetricsDailyTZ    = "metricsDailyTZ" // time zone of the daily energy rollup

	// metrics
	MetricsFillVersion = "metricsFillVersion"

	// optimizer
	OptimizerChargingStrategy   = "optimizerChargingStrategy"
	OptimizerChargingStrategies = "optimizerChargingStrategies"
	OptimizerRiskProfile        = "optimizerRiskProfile"

	// battery status
	Battery     = "battery"
	BatteryMode = "batteryMode"

	// external battery control
	BatteryModeExternal = "batteryModeExternal"

	// smart charging
	SmartCostAvailable           = "smartCostAvailable"           // smart cost available
	SmartFeedInPriorityAvailable = "smartFeedInPriorityAvailable" // smart feed-in priority available
)
