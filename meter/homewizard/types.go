package homewizard

// ApiResponse returns allows you to get basic information from the HomeWizard Energy Socket
// https://api-documentation.homewizard.com/docs/v1/api/
type ApiResponse struct {
	ProductType string `json:"product_type"`
	ApiVersion  string `json:"api_version"`
}

// StateResponse returns the actual state of the HomeWizard Energy Socket
// https://api-documentation.homewizard.com/docs/v1/state/
type StateResponse struct {
	PowerOn bool `json:"power_on"`
}

// DataResponse returns the most recent measurements from the HomeWizard device
// https://api-documentation.homewizard.com/docs/v1/measurement/
type DataResponse struct {
	ActivePowerW          float64  `json:"active_power_w"`
	ActivePowerL1W        float64  `json:"active_power_l1_w"`
	ActivePowerL2W        float64  `json:"active_power_l2_w"`
	ActivePowerL3W        float64  `json:"active_power_l3_w"`
	TotalPowerImportT1kWh float64  `json:"total_power_import_t1_kwh"`
	TotalPowerImportT2kWh float64  `json:"total_power_import_t2_kwh"`
	TotalPowerImportT3kWh float64  `json:"total_power_import_t3_kwh"`
	TotalPowerImportT4kWh float64  `json:"total_power_import_t4_kwh"`
	TotalPowerExportT1kWh float64  `json:"total_power_export_t1_kwh"`
	TotalPowerExportT2kWh float64  `json:"total_power_export_t2_kwh"`
	TotalPowerExportT3kWh float64  `json:"total_power_export_t3_kwh"`
	TotalPowerExportT4kWh float64  `json:"total_power_export_t4_kwh"`
	ActiveCurrentA        float64  `json:"active_current_a"`
	ActiveVoltageV        float64  `json:"active_voltage_v"`
	ActiveCurrentL1A      *float64 `json:"active_current_l1_a"`
	ActiveCurrentL2A      *float64 `json:"active_current_l2_a"`
	ActiveCurrentL3A      *float64 `json:"active_current_l3_a"`
	ActiveVoltageL1V      *float64 `json:"active_voltage_l1_v"`
	ActiveVoltageL2V      *float64 `json:"active_voltage_l2_v"`
	ActiveVoltageL3V      *float64 `json:"active_voltage_l3_v"`
}

// singlePhase reports whether only a single phase is measured. 1p kWh meters and sockets report
// totals without phase index, P1 meters on a 1p connection report L1 only.
func (r DataResponse) singlePhase() bool {
	if r.ActiveCurrentL1A != nil {
		return r.ActiveCurrentL2A == nil && r.ActiveCurrentL3A == nil
	}
	return r.ActiveVoltageV != 0
}
