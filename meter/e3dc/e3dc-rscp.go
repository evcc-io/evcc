package e3dc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

// Connection owns serialized RSCP access and queues battery-mode updates.
type Connection struct {
	ctx         context.Context
	cancel      context.CancelFunc
	requests    chan rscpRequest
	modeUpdates chan api.BatteryMode
	modeMu      sync.Mutex
	controlOnce sync.Once
	controlErr  error
}

// rscpRequest describes one or more RSCP messages and the channel for their result.
type rscpRequest struct {
	messages []rscp.Message
	multiple bool
	response chan rscpResponse
}

// rscpResponse carries the result of an RSCP request back to its caller.
type rscpResponse struct {
	message  *rscp.Message
	messages []rscp.Message
	err      error
}

// CreateConnection creates an RSCP connection to the E3/DC device.
func CreateConnection(cfg rscp.ClientConfig) (*Connection, error) {
	client, err := rscp.NewClient(cfg)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	conn := &Connection{
		ctx:         ctx,
		cancel:      cancel,
		requests:    make(chan rscpRequest),
		modeUpdates: make(chan api.BatteryMode, 1),
	}

	go conn.connectionLoop(ctx, client, cfg)

	return conn, nil
}

// Stop cancels the connection and releases its RSCP client.
func (m *Connection) Stop() {
	m.cancel()
}

// connectionLoop owns the RSCP client, serializes requests, and reconnects after failures.
func (m *Connection) connectionLoop(ctx context.Context, client *rscp.Client, cfg rscp.ClientConfig) {
	defer func() {
		if client != nil {
			client.Disconnect()
		}
	}()

	for {
		var request rscpRequest
		select {
		case <-ctx.Done():
			return
		case request = <-m.requests:
			if ctx.Err() != nil {
				request.response <- rscpResponse{err: ctx.Err()}
				return
			}
		}

		if client == nil {
			var err error
			client, err = rscp.NewClient(cfg)
			if err != nil {
				request.response <- rscpResponse{err: err}
				continue
			}
		}

		response := sendRSCPRequest(client, request)
		if response.err != nil {
			client.Disconnect()
			client = nil
			if ctx.Err() != nil {
				request.response <- rscpResponse{err: ctx.Err()}
				return
			}
			client, response.err = rscp.NewClient(cfg)
			if response.err == nil {
				response = sendRSCPRequest(client, request)
			}
		}
		request.response <- response
	}
}

// sendRSCPRequest dispatches a single or multiple-message request through the client.
func sendRSCPRequest(client *rscp.Client, request rscpRequest) rscpResponse {
	if request.multiple {
		messages, err := client.SendMultiple(request.messages)
		return rscpResponse{messages: messages, err: err}
	}

	message, err := client.Send(request.messages[0])
	return rscpResponse{message: message, err: err}
}

// retryMessage sends one RSCP message and waits for its response.
func (m *Connection) retryMessage(msg rscp.Message) (*rscp.Message, error) {
	response := make(chan rscpResponse, 1)
	request := rscpRequest{
		messages: []rscp.Message{msg},
		response: response,
	}
	select {
	case <-m.ctx.Done():
		return nil, m.ctx.Err()
	case m.requests <- request:
	}
	var result rscpResponse
	select {
	case <-m.ctx.Done():
		return nil, m.ctx.Err()
	case result = <-response:
	}
	return result.message, result.err
}

// retryMessages sends multiple RSCP messages as one request and waits for their responses.
func (m *Connection) retryMessages(msgs []rscp.Message) ([]rscp.Message, error) {
	response := make(chan rscpResponse, 1)
	request := rscpRequest{
		messages: msgs,
		multiple: true,
		response: response,
	}
	select {
	case <-m.ctx.Done():
		return nil, m.ctx.Err()
	case m.requests <- request:
	}
	var result rscpResponse
	select {
	case <-m.ctx.Done():
		return nil, m.ctx.Err()
	case result = <-response:
	}
	return result.messages, result.err
}

// sysSpecs reads the device's fixed maximum battery charge and discharge power.
func (m *Connection) sysSpecs() (uint32, uint32, error) {
	res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_GET_SYS_SPECS, nil))
	if err != nil {
		return 0, 0, err
	}

	specs, err := rscpValue(*res, func(v any) ([]rscp.Message, error) {
		specs, ok := v.([]rscp.Message)
		if !ok {
			return nil, fmt.Errorf("invalid sys specs: %T", v)
		}
		return specs, nil
	})
	if err != nil {
		return 0, 0, err
	}

	var maxCharge, maxDischarge uint32
	for _, spec := range specs {
		var name string
		var value uint32
		els, _ := spec.Value.([]rscp.Message)
		for _, el := range els {
			switch el.Tag {
			case rscp.EMS_SYS_SPEC_NAME:
				name = cast.ToString(el.Value)
			case rscp.EMS_SYS_SPEC_VALUE_INT:
				value = cast.ToUint32(el.Value)
			}
		}

		switch name {
		case "maxBatChargePower":
			maxCharge = value
		case "maxBatDischargPower": // sic
			maxDischarge = value
		}
	}

	if maxCharge == 0 || maxDischarge == 0 {
		return 0, 0, errors.New("missing battery power limits in sys specs")
	}

	return maxCharge, maxDischarge, nil
}

// EmergencyPowerReserveSoc reads the E3/DC emergency-power reserve percentage.
func (m *Connection) EmergencyPowerReserveSoc() (float64, error) {
	res, err := m.retryMessage(*rscp.NewMessage(rscp.SE_REQ_EP_RESERVE, nil))
	if err != nil {
		return 0, err
	}

	return parseEmergencyPowerReserveSoc(*res)
}

// parseEmergencyPowerReserveSoc extracts and validates the reserve percentage from its RSCP container.
func parseEmergencyPowerReserveSoc(message rscp.Message) (float64, error) {
	if message.Tag != rscp.SE_EP_RESERVE {
		return 0, fmt.Errorf("invalid e3dc emergency reserve response tag: %s", message.Tag)
	}

	params, err := rscpValue(message, func(v any) ([]rscp.Message, error) {
		params, ok := v.([]rscp.Message)
		if !ok {
			return nil, fmt.Errorf("invalid e3dc emergency reserve response: %T", v)
		}
		return params, nil
	})
	if err != nil {
		return 0, err
	}

	for _, param := range params {
		if param.Tag != rscp.SE_PARAM_EP_RESERVE {
			continue
		}

		reserve, err := cast.ToFloat64E(param.Value)
		if err != nil {
			return 0, fmt.Errorf("invalid e3dc emergency reserve value: %w", err)
		}
		if math.IsNaN(reserve) || math.IsInf(reserve, 0) || reserve < 0 || reserve > 100 {
			return 0, fmt.Errorf("invalid e3dc emergency reserve percentage: %v", reserve)
		}
		return reserve, nil
	}

	return 0, errors.New("missing e3dc emergency reserve percentage")
}

// CurrentPower reads a power measurement selected by usage.
func (m *Connection) CurrentPower(usage templates.Usage, externalPower bool) (float64, error) {
	switch usage {
	case templates.UsageGrid:
		res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_POWER_GRID, nil))
		if err != nil {
			return 0, err
		}
		return rscpValue(*res, cast.ToFloat64E)

	case templates.UsagePV:
		res, err := m.retryMessages([]rscp.Message{
			*rscp.NewMessage(rscp.EMS_REQ_POWER_PV, nil),
			*rscp.NewMessage(rscp.EMS_REQ_POWER_ADD, nil),
		})
		if err != nil {
			return 0, err
		}

		values, err := rscpValues(res, cast.ToFloat64E)
		if err != nil {
			return 0, err
		}

		if externalPower {
			return values[0] - values[1], nil
		}

		return values[0], nil

	case templates.UsageBattery:
		res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_POWER_BAT, nil))
		if err != nil {
			return 0, err
		}
		pwr, err := rscpValue(*res, cast.ToFloat64E)
		if err != nil {
			return 0, err
		}

		return -pwr, nil

	default:
		return 0, api.ErrNotAvailable
	}
}

// BatterySoc reads the current battery state of charge.
func (m *Connection) BatterySoc() (float64, error) {
	res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_BAT_SOC, nil))
	if err != nil {
		return 0, err
	}

	return rscpValue(*res, cast.ToFloat64E)
}

// controlReadings reads emergency status, battery SoC, and grid power in one RSCP request.
func (m *Connection) controlReadings() ([]rscp.Message, error) {
	res, err := m.retryMessages([]rscp.Message{
		*rscp.NewMessage(rscp.EMS_REQ_EMERGENCY_POWER_STATUS, nil),
		*rscp.NewMessage(rscp.EMS_REQ_BAT_SOC, nil),
		*rscp.NewMessage(rscp.EMS_REQ_POWER_GRID, nil),
	})
	if err != nil {
		return nil, err
	}
	if len(res) != 3 {
		return nil, fmt.Errorf("invalid e3dc control reading count: %d", len(res))
	}

	return res, nil
}

func parseEmergencyPowerStatus(message rscp.Message) (uint8, error) {
	return rscpValue(message, func(v any) (uint8, error) {
		status, ok := v.(uint8)
		if !ok {
			return 0, fmt.Errorf("invalid emergency power status: %T", v)
		}
		return status, nil
	})
}

// rscpError extracts and joins RSCP errors, including errors nested in containers.
func rscpError(msg ...rscp.Message) error {
	var errs []error
	for _, m := range msg {
		if m.DataType == rscp.Error {
			errs = append(errs, errors.New(rscp.RscpError(cast.ToUint32(m.Value)).String()))
		}
		if nested, ok := m.Value.([]rscp.Message); ok {
			if err := rscpError(nested...); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// rscpValue checks an RSCP message for protocol errors before decoding its value.
func rscpValue[T any](msg rscp.Message, fun func(any) (T, error)) (T, error) {
	var zero T
	if err := rscpError(msg); err != nil {
		return zero, err
	}

	return fun(msg.Value)
}

// rscpValues decodes several RSCP messages and stops at the first protocol or conversion error.
func rscpValues[T any](msg []rscp.Message, fun func(any) (T, error)) ([]T, error) {
	res := make([]T, 0, len(msg))

	for _, m := range msg {
		v, err := rscpValue(m, fun)
		if err != nil {
			return nil, err
		}

		res = append(res, v)
	}

	return res, nil
}
