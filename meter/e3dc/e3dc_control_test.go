package e3dc

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/spali/go-rscp/rscp"
)

// TestChargeModeUsesGridChargeAndSOCLimit checks mode queuing and charging boundaries.
func TestChargeModeUsesGridChargeAndSOCLimit(t *testing.T) {
	connection := &Connection{modeUpdates: make(chan api.BatteryMode, 1)}
	if err := connection.SetBatteryMode(api.BatteryNormal); err != nil {
		t.Fatal(err)
	}
	if err := connection.SetBatteryMode(api.BatteryCharge); err != nil {
		t.Fatal(err)
	}
	if mode := <-connection.modeUpdates; mode != api.BatteryCharge {
		t.Fatalf("expected requested charge mode, got %s", mode)
	}

	requests := &Connection{requests: make(chan rscpRequest)}
	control := &batteryControl{
		connection: requests,
		config:     ControlConfig{MaxSoc: 80},
		mode:       api.BatteryCharge,
		maxCharge:  5000,
	}

	apply := func(inputs controlInputs, at time.Time, wantMode e3dcPowerMode, wantPower int32) {
		t.Helper()
		result := make(chan error, 1)
		go func() {
			result <- control.applyBatteryMode(inputs, at)
		}()

		request := <-requests.requests
		contents, ok := request.messages[0].Value.([]rscp.Message)
		if request.messages[0].Tag != rscp.EMS_REQ_SET_POWER ||
			!ok || len(contents) != 2 ||
			contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
			contents[0].Value != uint8(wantMode) ||
			contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
			contents[1].Value != wantPower {
			t.Fatalf("unexpected charge command: %+v", request.messages[0])
		}
		request.response <- rscpResponse{message: &rscp.Message{}}
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}

	now := time.Unix(0, 0)
	apply(controlInputs{batterySoc: 50}, now, e3dcPowerModeGridCharge, 5000)
	if control.state != controlCharge {
		t.Fatalf("expected charge state, got %s", control.state)
	}

	apply(controlInputs{batterySoc: 80}, now.Add(time.Second), e3dcPowerModeIdle, 0)
	if control.state != controlIdle {
		t.Fatalf("expected idle at max SoC, got %s", control.state)
	}
}

// TestBatteryNormalReturnsControlToE3DC checks that normal mode always sends AUTO without reading measurements.
func TestBatteryNormalReturnsControlToE3DC(t *testing.T) {
	connection := &Connection{requests: make(chan rscpRequest, 1)}
	control := &batteryControl{
		connection:    connection,
		mode:          api.BatteryNormal,
		state:         controlDischarge,
		lastPowerMode: e3dcPowerModeDischarge,
	}
	result := make(chan error, 1)

	go func() {
		result <- control.controlCycle(time.Unix(0, 0))
	}()
	request := <-connection.requests
	if got := request.messages[0].Tag; got != rscp.EMS_REQ_SET_POWER {
		t.Fatalf("expected power control request, got %s", got)
	}
	contents, ok := request.messages[0].Value.([]rscp.Message)
	if !ok || len(contents) != 2 ||
		contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
		contents[0].Value != uint8(e3dcPowerModeAuto) ||
		contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
		contents[1].Value != int32(0) {
		t.Fatalf("expected AUTO setpoint, got %+v", request.messages[0])
	}
	request.response <- rscpResponse{message: &rscp.Message{}}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if control.state != controlAutomatic {
		t.Fatalf("expected automatic state, got %s", control.state)
	}
}

// TestHoldChargeTracksGridPower waits before discharging and adjusts for import and export.
func TestHoldChargeTracksGridPower(t *testing.T) {
	connection := &Connection{requests: make(chan rscpRequest)}
	control := &batteryControl{
		connection: connection,
		config: ControlConfig{
			MaxGridPower:   200,
			SupportTimeout: 10 * time.Second,
		},
		mode:         api.BatteryHoldCharge,
		minSoc:       10,
		maxDischarge: 1000,
	}
	inputs := controlInputs{batterySoc: 50, gridPower: 250}
	now := time.Unix(0, 0)

	apply := func(at time.Time, wantMode e3dcPowerMode, wantPower int32, expectRequest bool) {
		t.Helper()
		result := make(chan error, 1)
		go func() {
			result <- control.applyBatteryMode(inputs, at)
		}()

		if expectRequest {
			request := <-connection.requests
			contents, ok := request.messages[0].Value.([]rscp.Message)
			if request.messages[0].Tag != rscp.EMS_REQ_SET_POWER ||
				!ok || len(contents) != 2 ||
				contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
				contents[0].Value != uint8(wantMode) ||
				contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
				contents[1].Value != wantPower {
				t.Fatalf("unexpected power command: %+v", request.messages[0])
			}
			request.response <- rscpResponse{message: &rscp.Message{}}
		}

		if err := <-result; err != nil {
			t.Fatal(err)
		}
		if !expectRequest {
			select {
			case request := <-connection.requests:
				t.Fatalf("unexpected power command: %+v", request.messages)
			default:
			}
		}
	}

	apply(now, e3dcPowerModeIdle, 0, true)
	if control.state != controlDelay {
		t.Fatalf("expected delayed state, got %s", control.state)
	}

	apply(now.Add(5*time.Second), e3dcPowerModeIdle, 0, false)
	if control.state != controlDelay {
		t.Fatalf("expected delay to continue before timeout, got %s", control.state)
	}

	apply(now.Add(10*time.Second), e3dcPowerModeDischarge, 250, true)
	if control.state != controlDischarge {
		t.Fatalf("expected discharge after timeout, got %s", control.state)
	}

	inputs.gridPower = 100
	apply(now.Add(11*time.Second), e3dcPowerModeDischarge, 300, true)
	if control.wantedPower != 300 {
		t.Fatalf("grid import should increase the discharge target, got %.0f W", control.wantedPower)
	}

	inputs.gridPower = -100
	apply(now.Add(12*time.Second), e3dcPowerModeDischarge, 250, true)
	if control.wantedPower != 250 {
		t.Fatalf("grid export should reduce the discharge target, got %.0f W", control.wantedPower)
	}

	inputs.gridPower = -300
	apply(now.Add(13*time.Second), e3dcPowerModeIdle, 0, true)
	if control.state != controlIdle || control.wantedPower != 0 {
		t.Fatalf("expected discharge to stop when export exceeds target, got state=%s target=%.0f W", control.state, control.wantedPower)
	}
}

// TestHoldDischargeAllowsSolarCharging checks that HoldDischarge still accepts PV charging.
func TestHoldDischargeAllowsSolarCharging(t *testing.T) {
	connection := &Connection{requests: make(chan rscpRequest)}
	control := &batteryControl{
		connection: connection,
		config:     ControlConfig{MaxSoc: 80},
		mode:       api.BatteryHoldDischarge,
		maxCharge:  4000,
	}
	result := make(chan error, 1)

	go func() {
		result <- control.applyBatteryMode(controlInputs{batterySoc: 50}, time.Unix(0, 0))
	}()

	request := <-connection.requests
	contents, ok := request.messages[0].Value.([]rscp.Message)
	if request.messages[0].Tag != rscp.EMS_REQ_SET_POWER ||
		!ok || len(contents) != 2 ||
		contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
		contents[0].Value != uint8(e3dcPowerModeSolarCharge) ||
		contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
		contents[1].Value != int32(4000) {
		t.Fatalf("expected solar charge command, got %+v", request.messages[0])
	}
	request.response <- rscpResponse{message: &rscp.Message{}}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if control.state != controlCharge {
		t.Fatalf("expected charge state, got %s", control.state)
	}
}

// TestApplyPendingModeUsesLatestRequest checks that queued updates coalesce to the latest mode.
func TestApplyPendingModeUsesLatestRequest(t *testing.T) {
	connection := &Connection{modeUpdates: make(chan api.BatteryMode, 2)}
	control := &batteryControl{
		connection: connection,
		mode:       api.BatteryNormal,
	}
	connection.modeUpdates <- api.BatteryCharge
	connection.modeUpdates <- api.BatteryHoldCharge

	control.applyPendingMode()

	if control.mode != api.BatteryHoldCharge {
		t.Fatalf("expected latest mode to be applied, got %s", control.mode)
	}
}

// TestDischargePowerLimit checks that a configured limit caps the dynamic setpoint.
func TestDischargePowerLimit(t *testing.T) {
	connection := &Connection{requests: make(chan rscpRequest)}
	m := &batteryControl{
		connection:   connection,
		config:       ControlConfig{DischargeLimit: 300, MaxGridPower: 200},
		mode:         api.BatteryHoldCharge,
		state:        controlDischarge,
		wantedPower:  500,
		maxDischarge: 1000,
	}
	result := make(chan error, 1)

	go func() {
		result <- m.applyBatteryMode(controlInputs{batterySoc: 50, gridPower: 500}, time.Unix(0, 0))
	}()

	request := <-connection.requests
	contents, ok := request.messages[0].Value.([]rscp.Message)
	if request.messages[0].Tag != rscp.EMS_REQ_SET_POWER ||
		!ok || len(contents) != 2 ||
		contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
		contents[0].Value != uint8(e3dcPowerModeDischarge) ||
		contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
		contents[1].Value != int32(300) {
		t.Fatalf("expected discharge limited to 300 W, got %+v", request.messages[0])
	}
	request.response <- rscpResponse{message: &rscp.Message{}}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

// TestEffectiveMinSoc uses the stricter configured or device reserve.
func TestEffectiveMinSoc(t *testing.T) {
	tests := []struct {
		evcc   float64
		device float64
		want   float64
	}{
		{evcc: 10, device: 15, want: 15},
		{evcc: 20, device: 15, want: 20},
		{evcc: 15, device: 15, want: 15},
	}

	for _, tt := range tests {
		if got := effectiveMinSoc(tt.evcc, tt.device); got != tt.want {
			t.Errorf("effectiveMinSoc(%v, %v) = %v, want %v", tt.evcc, tt.device, got, tt.want)
		}
	}
}

// TestReserveLimitProtectsExplicitBatteryModes checks that explicit modes respect the reserve.
func TestReserveLimitProtectsExplicitBatteryModes(t *testing.T) {
	tests := []struct {
		mode      api.BatteryMode
		powerMode e3dcPowerMode
		setpoint  int32
	}{
		{mode: api.BatteryHoldDischarge, powerMode: e3dcPowerModeSolarCharge, setpoint: 5000},
		{mode: api.BatteryCharge, powerMode: e3dcPowerModeGridCharge, setpoint: 5000},
		{mode: api.BatteryHoldCharge, powerMode: e3dcPowerModeIdle, setpoint: 0},
	}

	for _, tt := range tests {
		t.Run(tt.mode.String(), func(t *testing.T) {
			connection := &Connection{requests: make(chan rscpRequest)}
			control := &batteryControl{
				connection: connection,
				config:     ControlConfig{MaxSoc: 100},
				mode:       tt.mode,
				maxCharge:  5000,
				minSoc:     10,
			}
			result := make(chan error, 1)

			go func() {
				handled, err := control.applyReserveLimit(controlInputs{
					batterySoc: 10.5,
				}, time.Unix(0, 0))
				if err == nil && !handled {
					err = errors.New("reserve limit was not applied")
				}
				result <- err
			}()

			request := <-connection.requests
			contents, ok := request.messages[0].Value.([]rscp.Message)
			if !ok {
				t.Fatalf("expected power control container, got %T", request.messages[0].Value)
			}
			if len(contents) != 2 ||
				contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
				contents[0].Value != uint8(tt.powerMode) ||
				contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
				contents[1].Value != tt.setpoint {
				t.Fatalf("unexpected reserve power control: %+v", contents)
			}

			request.response <- rscpResponse{message: &rscp.Message{}}
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestEmergencyOverrideResetsEveryState checks that non-active status returns control to AUTO.
func TestEmergencyOverrideResetsEveryState(t *testing.T) {
	now := time.Unix(0, 0)
	states := []controlState{
		controlAutomatic,
		controlIdle,
		controlCharge,
		controlDischarge,
		controlDelay,
	}

	for _, state := range states {
		m := &batteryControl{
			state: state,
		}
		if !m.applyEmergencyOverride(1, now) {
			t.Fatalf("expected emergency override for state %s", state)
		}
		if m.state != controlAutomatic {
			t.Fatalf("expected state AUTO, got state=%s", m.state)
		}
	}

	active := &batteryControl{state: controlDischarge}
	if active.applyEmergencyOverride(2, now) {
		t.Fatal("expected status 2 to allow the selected control mode")
	}
	if active.state != controlDischarge {
		t.Fatalf("status 2 changed control state: state=%s", active.state)
	}
}

// TestEmergencyOverrideControlsBatteryMode returns control to E3/DC when emergency backup is unavailable.
func TestEmergencyOverrideControlsBatteryMode(t *testing.T) {
	for _, tt := range []struct {
		status     uint8
		powerMode  e3dcPowerMode
		powerValue int32
	}{
		{status: 1, powerMode: e3dcPowerModeAuto},
		{status: 2, powerMode: e3dcPowerModeGridCharge, powerValue: 4000},
	} {
		t.Run(fmt.Sprintf("status-%d", tt.status), func(t *testing.T) {
			connection := &Connection{requests: make(chan rscpRequest)}
			control := &batteryControl{
				connection:    connection,
				config:        ControlConfig{MaxSoc: 100},
				mode:          api.BatteryCharge,
				maxCharge:     4000,
				minSoc:        10,
				lastPowerMode: e3dcPowerModeDischarge,
			}
			result := make(chan error, 1)

			go func() {
				result <- control.controlCycle(time.Unix(0, 0))
			}()

			measurementsRequest := <-connection.requests
			if !measurementsRequest.multiple || len(measurementsRequest.messages) != 3 ||
				measurementsRequest.messages[0].Tag != rscp.EMS_REQ_EMERGENCY_POWER_STATUS ||
				measurementsRequest.messages[1].Tag != rscp.EMS_REQ_BAT_SOC ||
				measurementsRequest.messages[2].Tag != rscp.EMS_REQ_POWER_GRID {
				t.Fatalf("expected combined emergency status, SoC, and grid-power request, got %+v", measurementsRequest.messages)
			}
			soc := float64(10.5)
			if tt.status != 2 {
				soc = 101
			}
			measurementsRequest.response <- rscpResponse{messages: []rscp.Message{
				{Value: tt.status},
				{Value: soc},
				{Value: float64(0)},
			}}

			powerRequest := <-connection.requests
			contents, ok := powerRequest.messages[0].Value.([]rscp.Message)
			if !ok || len(contents) != 2 ||
				contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
				contents[0].Value != uint8(tt.powerMode) ||
				contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
				contents[1].Value != tt.powerValue {
				t.Fatalf("unexpected power command for emergency status %d: %+v", tt.status, powerRequest.messages[0])
			}
			powerRequest.response <- rscpResponse{message: &rscp.Message{}}

			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestParseEmergencyPowerReserveSoc reads the reserve percentage from the E3/DC response container.
func TestParseEmergencyPowerReserveSoc(t *testing.T) {
	message := rscp.Message{
		Tag:      rscp.SE_EP_RESERVE,
		DataType: rscp.Container,
		Value: []rscp.Message{
			{
				Tag:      rscp.SE_PARAM_EP_RESERVE,
				DataType: rscp.Float32,
				Value:    float32(12.5),
			},
		},
	}

	reserve, err := parseEmergencyPowerReserveSoc(message)
	if err != nil {
		t.Fatal(err)
	}
	if reserve != 12.5 {
		t.Fatalf("expected 12.5%% reserve, got %.1f%%", reserve)
	}

	for _, invalid := range []rscp.Message{
		{
			Tag:      rscp.SE_EP_RESERVE,
			DataType: rscp.Container,
			Value:    []rscp.Message{},
		},
		{
			Tag:      rscp.SE_EP_RESERVE,
			DataType: rscp.Container,
			Value: []rscp.Message{
				{
					Tag:      rscp.SE_PARAM_EP_RESERVE,
					DataType: rscp.Float32,
					Value:    float32(101),
				},
			},
		},
	} {
		if _, err := parseEmergencyPowerReserveSoc(invalid); err == nil {
			t.Fatal("expected invalid reserve response to fail")
		}
	}
}

// TestControlReadingsUsesSingleRequest checks that status and measurements share one RSCP request.
func TestControlReadingsUsesSingleRequest(t *testing.T) {
	connection := &Connection{requests: make(chan rscpRequest)}
	result := make(chan struct {
		readings []rscp.Message
		err      error
	}, 1)

	go func() {
		readings, err := connection.controlReadings()
		result <- struct {
			readings []rscp.Message
			err      error
		}{readings: readings, err: err}
	}()

	request := <-connection.requests
	if !request.multiple || len(request.messages) != 3 ||
		request.messages[0].Tag != rscp.EMS_REQ_EMERGENCY_POWER_STATUS ||
		request.messages[1].Tag != rscp.EMS_REQ_BAT_SOC ||
		request.messages[2].Tag != rscp.EMS_REQ_POWER_GRID {
		t.Fatalf("expected one combined emergency status, SoC, and grid-power request, got %+v", request.messages)
	}

	request.response <- rscpResponse{messages: []rscp.Message{
		{Value: uint8(2)},
		{Value: float64(75)},
		{Value: float64(420)},
	}}
	got := <-result
	if got.err != nil {
		t.Fatal(got.err)
	}
	if len(got.readings) != 3 || got.readings[0].Value != uint8(2) ||
		got.readings[1].Value != float64(75) || got.readings[2].Value != float64(420) {
		t.Fatalf("unexpected control readings: %+v", got.readings)
	}
}

// TestControlCycleReturnsInvalidMeasurementsWithoutChangingPowerMode verifies that parse failures do not send a fallback setpoint.
func TestControlCycleReturnsInvalidMeasurementsWithoutChangingPowerMode(t *testing.T) {
	connection := &Connection{requests: make(chan rscpRequest, 1)}
	control := &batteryControl{
		connection:    connection,
		mode:          api.BatteryHoldCharge,
		state:         controlDischarge,
		lastPowerMode: e3dcPowerModeDischarge,
	}
	result := make(chan error, 1)

	go func() {
		result <- control.controlCycle(time.Unix(0, 0))
	}()

	request := <-connection.requests
	request.response <- rscpResponse{messages: []rscp.Message{
		{Value: uint8(2)},
		{Value: float64(101)},
		{Value: float64(0)},
	}}

	if err := <-result; err == nil {
		t.Fatal("expected invalid SoC to fail the control cycle")
	}
	if control.state != controlDischarge {
		t.Fatalf("invalid measurements changed controller state: state=%s", control.state)
	}
	select {
	case request := <-connection.requests:
		t.Fatalf("invalid measurements sent a fallback power command: %+v", request.messages)
	default:
	}
}

// TestPowerControlMessage checks that the request contains only the dynamic control fields.
func TestPowerControlMessage(t *testing.T) {
	modes := []struct {
		mode  e3dcPowerMode
		value uint8
	}{
		{mode: e3dcPowerModeAuto, value: 0},
		{mode: e3dcPowerModeIdle, value: 1},
		{mode: e3dcPowerModeDischarge, value: 2},
		{mode: e3dcPowerModeSolarCharge, value: 3},
		{mode: e3dcPowerModeGridCharge, value: 4},
	}
	for _, mode := range modes {
		if got := uint8(mode.mode); got != mode.value {
			t.Errorf("%v mode value = %d, want %d", mode.mode, got, mode.value)
		}
	}

	message := e3dcPowerControl(e3dcPowerModeDischarge, 300)
	if message.Tag != rscp.EMS_REQ_SET_POWER {
		t.Fatalf("expected SET_POWER container, got %s", message.Tag)
	}

	contents, ok := message.Value.([]rscp.Message)
	if !ok {
		t.Fatalf("expected SET_POWER container contents, got %T", message.Value)
	}
	if len(contents) != 2 ||
		contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE ||
		contents[0].Value != uint8(e3dcPowerModeDischarge) ||
		contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE ||
		contents[1].Value != int32(300) {
		t.Fatalf("unexpected SET_POWER contents: %+v", contents)
	}
}

// TestSendPowerControlDeduplicatesAndRefreshes checks change-triggered sends and the refresh interval.
func TestSendPowerControlDeduplicatesAndRefreshes(t *testing.T) {
	connection := &Connection{requests: make(chan rscpRequest)}
	start := time.Unix(100, 0)
	control := &batteryControl{
		lastPowerMode: e3dcPowerModeAuto,
		lastPowerSent: start,
	}

	sendAndAcknowledge := func(mode e3dcPowerMode, power int32, now time.Time) {
		t.Helper()

		result := make(chan error, 1)
		go func() {
			result <- control.sendPowerControl(mode, power, now)
		}()

		request := <-connection.requests
		message := request.messages[0]
		contents, ok := message.Value.([]rscp.Message)
		if !ok || message.Tag != rscp.EMS_REQ_SET_POWER || len(contents) != 2 ||
			contents[0].Tag != rscp.EMS_REQ_SET_POWER_MODE || contents[0].Value != uint8(mode) ||
			contents[1].Tag != rscp.EMS_REQ_SET_POWER_VALUE || contents[1].Value != power {
			t.Fatalf("unexpected power control request: %+v", message)
		}

		request.response <- rscpResponse{message: &rscp.Message{}}
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}

	if err := control.sendPowerControl(e3dcPowerModeAuto, 0, start); err != nil {
		t.Fatalf("initial AUTO setpoint should not be sent: %v", err)
	}
	if err := control.sendPowerControl(e3dcPowerModeAuto, 0, start.Add(3*controlRefreshInterval)); err != nil {
		t.Fatalf("unchanged AUTO setpoint should not be refreshed: %v", err)
	}

	control.connection = connection
	sendAndAcknowledge(e3dcPowerModeIdle, 0, start.Add(time.Second))

	control.connection = nil
	if err := control.sendPowerControl(e3dcPowerModeIdle, 0, start.Add(8*time.Second)); err != nil {
		t.Fatalf("unchanged setpoint should not be sent early: %v", err)
	}

	control.connection = connection
	sendAndAcknowledge(e3dcPowerModeIdle, 0, start.Add(9*time.Second))
	sendAndAcknowledge(e3dcPowerModeDischarge, 300, start.Add(10*time.Second))
}
