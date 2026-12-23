package keys

const (
	AutarkyHome           = "autarkyHome"
	AutarkyLoadpoints     = "autarkyLoadpoints"
	Aux                   = "aux"
	AuxPower              = "auxPower"
	Circuits              = "circuits"
	Consumers             = "consumers"
	Country               = "country"
	Location              = "location"
	Currency              = "currency"
	Ext                   = "ext"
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

	// grid settings
	GridExportLimit  = "gridExportLimit"
	GridPeak         = "gridPeak"
	GridPeakDays     = "gridPeakDays"
	GridPeakBaseline = "gridPeakBaseline"
	GridPeakTarget   = "gridPeakTarget"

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
