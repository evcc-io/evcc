package charger

import (
	"github.com/lorenzodonini/ocpp-go/ocpp2.0.1/provisioning"
	"github.com/lorenzodonini/ocpp-go/ocpp2.0.1/remotecontrol"
	"github.com/lorenzodonini/ocpp-go/ocpp2.0.1/smartcharging"
	"github.com/lorenzodonini/ocpp-go/ocpp2.0.1/types"
)

// chargingStation20Handler answers the requests the CSMS sends during the test
type chargingStation20Handler struct {
	triggerC      chan remotecontrol.MessageTrigger
	phaseSwitchOK bool // value reported for ACPhaseSwitchingSupported
}

// provisioning.ChargingStationHandler

func (h *chargingStation20Handler) OnGetBaseReport(req *provisioning.GetBaseReportRequest) (*provisioning.GetBaseReportResponse, error) {
	return &provisioning.GetBaseReportResponse{Status: types.GenericDeviceModelStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnGetReport(req *provisioning.GetReportRequest) (*provisioning.GetReportResponse, error) {
	return &provisioning.GetReportResponse{Status: types.GenericDeviceModelStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnGetVariables(req *provisioning.GetVariablesRequest) (*provisioning.GetVariablesResponse, error) {
	val := "false"
	if h.phaseSwitchOK {
		val = "true"
	}

	results := make([]provisioning.GetVariableResult, 0, len(req.GetVariableData))
	for _, q := range req.GetVariableData {
		r := provisioning.GetVariableResult{
			Component:       q.Component,
			Variable:        q.Variable,
			AttributeStatus: provisioning.GetVariableStatusAccepted,
		}
		if q.Variable.Name == "ACPhaseSwitchingSupported" {
			r.AttributeValue = val
		} else {
			r.AttributeStatus = provisioning.GetVariableStatusUnknownVariable
		}
		results = append(results, r)
	}
	return &provisioning.GetVariablesResponse{GetVariableResult: results}, nil
}

func (h *chargingStation20Handler) OnReset(req *provisioning.ResetRequest) (*provisioning.ResetResponse, error) {
	return &provisioning.ResetResponse{Status: provisioning.ResetStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnSetNetworkProfile(req *provisioning.SetNetworkProfileRequest) (*provisioning.SetNetworkProfileResponse, error) {
	return &provisioning.SetNetworkProfileResponse{Status: provisioning.SetNetworkProfileStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnSetVariables(req *provisioning.SetVariablesRequest) (*provisioning.SetVariablesResponse, error) {
	return &provisioning.SetVariablesResponse{}, nil
}

// remotecontrol.ChargingStationHandler

func (h *chargingStation20Handler) OnRequestStartTransaction(req *remotecontrol.RequestStartTransactionRequest) (*remotecontrol.RequestStartTransactionResponse, error) {
	return &remotecontrol.RequestStartTransactionResponse{Status: remotecontrol.RequestStartStopStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnRequestStopTransaction(req *remotecontrol.RequestStopTransactionRequest) (*remotecontrol.RequestStopTransactionResponse, error) {
	return &remotecontrol.RequestStopTransactionResponse{Status: remotecontrol.RequestStartStopStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnTriggerMessage(req *remotecontrol.TriggerMessageRequest) (*remotecontrol.TriggerMessageResponse, error) {
	if h.triggerC != nil {
		select {
		case h.triggerC <- req.RequestedMessage:
		default:
		}
	}
	return &remotecontrol.TriggerMessageResponse{Status: remotecontrol.TriggerMessageStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnUnlockConnector(req *remotecontrol.UnlockConnectorRequest) (*remotecontrol.UnlockConnectorResponse, error) {
	return &remotecontrol.UnlockConnectorResponse{Status: remotecontrol.UnlockStatusUnlocked}, nil
}

// smartcharging.ChargingStationHandler

func (h *chargingStation20Handler) OnClearChargingProfile(req *smartcharging.ClearChargingProfileRequest) (*smartcharging.ClearChargingProfileResponse, error) {
	return &smartcharging.ClearChargingProfileResponse{Status: smartcharging.ClearChargingProfileStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnGetChargingProfiles(req *smartcharging.GetChargingProfilesRequest) (*smartcharging.GetChargingProfilesResponse, error) {
	return &smartcharging.GetChargingProfilesResponse{Status: smartcharging.GetChargingProfileStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnGetCompositeSchedule(req *smartcharging.GetCompositeScheduleRequest) (*smartcharging.GetCompositeScheduleResponse, error) {
	return &smartcharging.GetCompositeScheduleResponse{Status: smartcharging.GetCompositeScheduleStatusAccepted}, nil
}

func (h *chargingStation20Handler) OnSetChargingProfile(req *smartcharging.SetChargingProfileRequest) (*smartcharging.SetChargingProfileResponse, error) {
	return &smartcharging.SetChargingProfileResponse{Status: smartcharging.ChargingProfileStatusAccepted}, nil
}
