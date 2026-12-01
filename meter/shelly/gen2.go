package shelly

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/samber/lo"
)

// Gen2API endpoint reference: https://shelly-api-docs.shelly.cloud/gen2/

type Gen2RpcRequest struct {
	Id     int    `json:"id"`
	Src    string `json:"src"`
	Method string `json:"method"`
}

type Gen2SetRpcPost struct {
	Gen2RpcRequest
	On bool `json:"on"`
}

type Gen2Methods struct {
	Methods []string
}

type Gen2Config struct {
	Reverse bool
}

type Gen2SwitchStatus struct {
	Output bool
	Apower float64
	// nil on switches without power metering (Plus 1, Pro 3)
	Voltage *float64
	Current float64
	Aenergy struct {
		Total float64
	}
	// nil on devices without reverse energy metering- they omit the register entirely
	Ret_Aenergy *struct {
		Total float64
	}
}

// switchEnergy splits the switch registers into import and return energy (kWh).
// https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Switch#status
// NOTE: energy added to ret_aenergy is also added to aenergy, so aenergy holds
// both directions. Without the register aenergy is import only.
func switchEnergy(res Gen2SwitchStatus) (total, ret float64) {
	if res.Ret_Aenergy == nil {
		return res.Aenergy.Total / 1000, 0
	}
	return max(0, res.Aenergy.Total-res.Ret_Aenergy.Total) / 1000, res.Ret_Aenergy.Total / 1000
}

type Gen2EMStatus struct {
	TotalActPower float64 `json:"total_act_power"`
	ACurrent      float64 `json:"a_current"`
	BCurrent      float64 `json:"b_current"`
	CCurrent      float64 `json:"c_current"`
	AVoltage      float64 `json:"a_voltage"`
	BVoltage      float64 `json:"b_voltage"`
	CVoltage      float64 `json:"c_voltage"`
	AActPower     float64 `json:"a_act_power"`
	BActPower     float64 `json:"b_act_power"`
	CActPower     float64 `json:"c_act_power"`
}

type Gen2EMData struct {
	TotalAct    float64 `json:"total_act"`
	TotalActRet float64 `json:"total_act_ret"`
}

type Gen2EM1Status struct {
	Current  float64 `json:"current"`
	Voltage  float64 `json:"voltage"`
	ActPower float64 `json:"act_power"`
}

type Gen2EM1Data struct {
	TotalActEnergy    float64 `json:"total_act_energy"`
	TotalActRetEnergy float64 `json:"total_act_ret_energy"`
}

type Gen2ProAddOnGetPeripherals struct {
	DigitalOut map[string]any `json:"digital_out"`
}

var _ Generation = (*gen2)(nil)

const apisrc string = "evcc"

type gen2 struct {
	*request.Helper
	uri           string
	switchchannel int
	model         string
	methods       []string
	reversed      bool
	switchstatus  util.Cacheable[Gen2SwitchStatus]
	em1status     func() (Gen2EM1Status, error)
	em1data       func() (Gen2EM1Data, error)
	emstatus      func() (Gen2EMStatus, error)
	emdata        func() (Gen2EMData, error)
}

func (c *gen2) apiCall[T any](id int, method string) func() (T, error) {
	return func() (T, error) {
		var res T
		if err := c.execCmd(id, method, &res); err != nil {
			return res, err
		}
		return res, nil
	}
}

// gen2InitApi initializes the connection to the shelly gen2+ api and sets up the cached gen2SwitchStatus, gen2EM1Status and gen2EMStatus
func newGen2(helper *request.Helper, uri, model string, channel int, cache time.Duration) (*gen2, error) {
	// Shelly GEN 2+ API
	// https://shelly-api-docs.shelly.cloud/gen2/
	c := &gen2{
		Helper:        helper,
		uri:           fmt.Sprintf("%s/rpc", util.DefaultScheme(uri, "http")),
		switchchannel: channel,
		model:         model,
	}

	var res Gen2Methods
	if err := c.execCmd(channel, "Shelly.ListMethods", &res); err != nil {
		return nil, err
	}

	c.methods = res.Methods

	meterchannel := channel

	// Optional change of switchchannel for Pro shellies with peripherals
	if c.hasMethod("ProOutputAddon.GetPeripherals") {
		var err error
		c.switchchannel, err = c.getAddOnSwitchId(channel)
		if err != nil {
			return nil, err
		}

		// the add-on relay has no metering, measure on the device's first channel
		if channel == addOnSwitchID {
			meterchannel = 0
		}
	}

	if c.hasMethod("PM1.GetStatus") {
		c.switchstatus = util.ResettableCached(c.apiCall[Gen2SwitchStatus](meterchannel, "PM1.GetStatus"), cache)
	} else {
		c.switchstatus = util.ResettableCached(c.apiCall[Gen2SwitchStatus](c.switchchannel, "Switch.GetStatus"), cache)
	}
	// device-side "Reverse power measurement" setting (requires restart, hence static)
	var cfgMethod string
	cfgChannel := meterchannel
	switch {
	case c.hasEM1Endpoint():
		cfgMethod = "EM1.GetConfig"
	case c.hasMethod("PM1.GetStatus"):
		cfgMethod = "PM1.GetConfig"
	case c.hasMethod("Switch.GetStatus"):
		cfgMethod = "Switch.GetConfig"
		cfgChannel = c.switchchannel
	}

	if c.hasMethod(cfgMethod) {
		var cfg Gen2Config
		if err := c.execCmd(cfgChannel, cfgMethod, &cfg); err != nil {
			return nil, err
		}
		c.reversed = cfg.Reverse
	}

	c.em1status = util.Cached(c.apiCall[Gen2EM1Status](meterchannel, "EM1.GetStatus"), cache)
	c.em1data = util.Cached(c.apiCall[Gen2EM1Data](meterchannel, "EM1Data.GetStatus"), cache)
	c.emstatus = util.Cached(c.apiCall[Gen2EMStatus](meterchannel, "EM.GetStatus"), cache)
	c.emdata = util.Cached(c.apiCall[Gen2EMData](meterchannel, "EMData.GetStatus"), cache)

	return c, nil
}

// execCmd executes a shelly api gen2+ command and provides the response
func (c *gen2) execCmd(id int, method string, res any) error {
	data := &Gen2RpcRequest{
		Id:     id,
		Src:    apisrc,
		Method: method,
	}

	req, err := request.New(http.MethodPost, fmt.Sprintf("%s/%s", c.uri, method), request.MarshalJSON(data), request.JSONEncoding)
	if err != nil {
		return err
	}

	return c.DoJSON(req, &res)
}

// execCmd executes a shelly api gen2+ command and provides the response
func (c *gen2) execEnableCmd(id int, method string, enable bool, res any) error {
	data := &Gen2SetRpcPost{
		Gen2RpcRequest: Gen2RpcRequest{
			Id:     id,
			Src:    apisrc,
			Method: method,
		},
		On: enable,
	}

	req, err := request.New(http.MethodPost, fmt.Sprintf("%s/%s", c.uri, method), request.MarshalJSON(data), request.JSONEncoding)
	if err != nil {
		return err
	}

	return c.DoJSON(req, &res)
}

// CurrentPower implements the api.Meter interface
func (c *gen2) CurrentPower() (float64, error) {
	switch {
	case c.hasEM1Endpoint():
		res, err := c.em1status()
		return res.ActPower, err

	case c.hasEMEndpoint():
		res, err := c.emstatus()
		return res.TotalActPower, err

	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		return res.Apower, err

	default:
		return 0, fmt.Errorf("unknown shelly model: %s", c.model)
	}
}

// Gen2Enabled implements the Gen2 api.Charger interface
func (c *gen2) Enabled() (bool, error) {
	if c.hasSwitchEndpoint() {
		res, err := c.switchstatus.Get()
		return res.Output, err
	}

	return false, fmt.Errorf("unknown shelly model: %s", c.model)
}

// Gen2Enable implements the api.Charger interface
func (c *gen2) Enable(enable bool) error {
	var res Gen2SwitchStatus
	c.switchstatus.Reset()
	return c.execEnableCmd(c.switchchannel, "Switch.Set", enable, &res)
}

// TotalEnergy implements the api.MeterEnergy interface
func (c *gen2) TotalEnergy() (float64, error) {
	switch {
	case c.hasEM1Endpoint():
		res, err := c.em1data()
		return res.TotalActEnergy / 1000, err

	case c.hasEMEndpoint():
		res, err := c.emdata()
		return res.TotalAct / 1000, err

	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		total, _ := switchEnergy(res)
		return total, err

	default:
		return 0, fmt.Errorf("unknown shelly model: %s", c.model)
	}
}

// ReturnEnergy implements the api.MeterReturnEnergy interface
func (c *gen2) ReturnEnergy() (float64, error) {
	switch {
	case c.hasEM1Endpoint():
		res, err := c.em1data()
		return res.TotalActRetEnergy / 1000, err

	case c.hasEMEndpoint():
		res, err := c.emdata()
		return res.TotalActRet / 1000, err

	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		_, ret := switchEnergy(res)
		return ret, err

	default:
		return 0, fmt.Errorf("unknown shelly model: %s", c.model)
	}
}

// Currents implements the api.PhaseCurrents interface
func (c *gen2) Currents() (float64, float64, float64, error) {
	switch {
	case c.hasEM1Endpoint():
		res, err := c.em1status()
		return res.Current, 0, 0, err

	case c.hasEMEndpoint():
		res, err := c.emstatus()
		return res.ACurrent, res.BCurrent, res.CCurrent, err

	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		return res.Current, 0, 0, err

	default:
		return 0, 0, 0, fmt.Errorf("unknown shelly model: %s", c.model)
	}
}

// Voltages implements the api.PhaseVoltages interface
func (c *gen2) Voltages() (float64, float64, float64, error) {
	switch {
	case c.hasEM1Endpoint():
		res, err := c.em1status()
		return res.Voltage, 0, 0, err

	case c.hasEMEndpoint():
		res, err := c.emstatus()
		return res.AVoltage, res.BVoltage, res.CVoltage, err

	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		return lo.FromPtr(res.Voltage), 0, 0, err

	default:
		return 0, 0, 0, fmt.Errorf("unknown shelly model: %s", c.model)
	}
}

// Powers implements the api.PhasePowers interface
func (c *gen2) Powers() (float64, float64, float64, error) {
	switch {
	case c.hasEM1Endpoint():
		res, err := c.em1status()
		return res.ActPower, 0, 0, err

	case c.hasEMEndpoint():
		res, err := c.emstatus()
		return res.AActPower, res.BActPower, res.CActPower, err

	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		return res.Apower, 0, 0, err

	default:
		return 0, 0, 0, fmt.Errorf("unknown shelly model: %s", c.model)
	}
}

// Gen2+ models using Switch.GetStatus endpoint https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Switch#switchgetstatus-example
func (c *gen2) hasSwitchEndpoint() bool {
	return c.hasMethod("Switch.GetStatus") || c.hasMethod("PM1.GetStatus")
}

func (c *gen2) hasEM1Endpoint() bool {
	return c.hasMethod("EM1.GetStatus")
}

func (c *gen2) hasEMEndpoint() bool {
	return c.hasMethod("EM.GetStatus")
}

// IsThreePhase reports whether the device is a three-phase energy meter
func (c *gen2) IsThreePhase() bool {
	return c.hasEMEndpoint()
}

// IsReversed reports whether the device-side "Reverse power measurement" setting is enabled
func (c *gen2) IsReversed() bool {
	return c.reversed
}

// HasReturnEnergy reports whether the device measures energy in the return direction.
// Plain plugs omit ret_aenergy entirely, so the (cached) status decides.
func (c *gen2) HasReturnEnergy() bool {
	switch {
	case c.hasEM1Endpoint(), c.hasEMEndpoint():
		return true
	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		return err == nil && res.Ret_Aenergy != nil
	default:
		return false
	}
}

// HasPhases reports whether the device provides phase readings.
// Plain switches (Plus 1, Pro 3) omit voltage entirely, so the (cached) status decides.
func (c *gen2) HasPhases() bool {
	switch {
	case c.hasEM1Endpoint(), c.hasEMEndpoint():
		return true
	case c.hasSwitchEndpoint():
		res, err := c.switchstatus.Get()
		return err == nil && res.Voltage != nil
	default:
		return false
	}
}

// Gen2+ models using EM1.GetStatus endpoint for power and EM1Data.GetStatus for energy
// https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/EM1#em1getstatus-example
// https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/EM1Data#em1datagetstatus-example
func (c *gen2) hasMethod(method string) bool {
	return slices.Contains(c.methods, method)
}

const addOnSwitchID = 100

// getAddOnSwitchId returns the relay to switch. Devices without an own relay on the
// channel (Pro 3EM) switch the add-on relay instead.
func (c *gen2) getAddOnSwitchId(channel int) (int, error) {
	var res Gen2ProAddOnGetPeripherals
	if err := c.execCmd(channel, "ProOutputAddon.GetPeripherals", &res); err != nil {
		return channel, err
	}

	if !hasAddOnSwitch(res) || channel == addOnSwitchID {
		return channel, nil
	}

	var status map[string]json.RawMessage
	if err := c.execCmd(channel, "Shelly.GetStatus", &status); err != nil {
		return channel, err
	}

	if _, ok := status[fmt.Sprintf("switch:%d", channel)]; ok {
		return channel, nil
	}

	return addOnSwitchID, nil
}

func hasAddOnSwitch(res Gen2ProAddOnGetPeripherals) bool {
	_, ok := res.DigitalOut[fmt.Sprintf("switch:%d", addOnSwitchID)]
	return ok
}
