package saic

// upstream: https://github.com/SAIC-iSmart-API/saic-python-mqtt-gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/evcc-io/evcc/vehicle/saic/requests"
)

const (
	RegionEU = "https://gateway-mg-eu.soimt.com/api.app/v1/"
	RegionAU = "https://gateway-mg-au.soimt.com/api.app/v1/"
)

// request states; a valid result implies no background poll is running
type reqState int

const (
	stateInvalid reqState = iota // no pending value, no background poll
	stateValid                   // a background value is pending, return once
	stateRunning                 // background poll in progress
)

// API is an api.Vehicle implementation for SAIC cars
type API struct {
	*request.Helper
	identity *Identity
	log      *util.Logger

	mu     sync.Mutex
	state  reqState
	result requests.ChargeStatus // pending background response
	waking bool                  // wake-up in progress
}

// NewAPI creates a new vehicle
func NewAPI(log *util.Logger, identity *Identity) *API {
	v := &API{
		Helper:   request.NewHelper(log),
		identity: identity,
		log:      log,
	}

	v.Client.Transport = &transport.Decorator{
		Decorator: requests.Decorate,
		Base:      v.Client.Transport,
	}

	return v
}

// store saves a background response to be returned exactly once
func (v *API) store(res requests.ChargeStatus) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.result, v.state = res, stateValid
}

// take returns a pending value once, or ErrMustRetry while a poll runs. query
// is true when neither applies and the caller must start a new request.
func (v *API) take() (requests.ChargeStatus, error, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	switch v.state {
	case stateValid:
		v.state = stateInvalid
		return v.result, nil, false
	case stateRunning:
		return requests.ChargeStatus{}, api.ErrMustRetry, false
	default:
		return requests.ChargeStatus{}, nil, true
	}
}

func (v *API) doRepeatedRequest(path string, event_id string) error {
	token, err := v.identity.Token()
	if err != nil {
		return err
	}

	req, _ := requests.CreateRequest(
		v.identity.baseUrl,
		path,
		http.MethodGet,
		"",
		request.JSONContent,
		token.AccessToken,
		event_id)

	var res requests.Answer[requests.ChargeStatus]
	if _, err = v.doRequest(req, &res, false); err == nil {
		v.store(res.Data)
	}
	return err
}

// repeatRequest polls for the deferred answer in the background
func (v *API) repeatRequest(path string, event_id string) {
	for count := range 20 {
		time.Sleep(2 * time.Second)
		v.log.TRACE.Printf("repeated query %d", count)
		// success stores the value (stateValid); a hard error stops the loop
		if err := v.doRepeatedRequest(path, event_id); err != api.ErrMustRetry {
			break
		}
	}

	// reset so the next query starts fresh unless a value was stored
	v.mu.Lock()
	if v.state == stateRunning {
		v.state = stateInvalid
	}
	v.mu.Unlock()
}

// doRequest executes the request and decodes the answer. Undecodable answers are an error only if strict.
func (v *API) doRequest[T any](req *http.Request, result *requests.Answer[T], strict bool) (string, error) {
	resp, err := v.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	// expired session is rejected with 401 or 403, see openWB/core@d967ef3
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		v.log.TRACE.Printf("doRequest: %s", resp.Status)
		if err := v.identity.Login(); err != nil {
			return "", err
		}
		return "", api.ErrMustRetry
	}

	event_id := resp.Header.Get("event-id")

	body, err2 := requests.DecodeResponse(resp)
	if err2 != nil {
		return event_id, fmt.Errorf("decrypt: %w", err2)
	}

	v.log.TRACE.Printf("recv: %s", body)

	if err2 := json.Unmarshal(body, result); err2 != nil {
		if strict {
			return event_id, fmt.Errorf("decode response: %w", err2)
		}
	} else if result.Code != 0 {
		switch result.Code {
		case 4:
			err = api.ErrMustRetry
		case http.StatusUnauthorized, http.StatusForbidden:
			v.log.TRACE.Printf("doRequest: code %d", result.Code)
			if err = v.identity.Login(); err == nil {
				err = api.ErrMustRetry
			}
		default:
			err = fmt.Errorf("%d: %s", result.Code, result.Message)
		}
	}

	return event_id, err
}

/* Vehicles implements returns the /user/vehicles api
func (v *API) Vehicles() ([]Vehicle, error) {
	var res []Vehicle
	uri := fmt.Sprintf("%s/eadrax-vcs/v4/vehicles?apptimezone=120&appDateTime=%d", regions[v.region].CocoApiURI, time.Now().UnixMilli())
	err := v.GetJSON(uri, &res)
	return res, err
}
*/

func (v *API) Wakeup(vin string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.waking {
		v.log.DEBUG.Println("wake-up: already in progress")
		return nil
	}
	v.waking = true

	go func() {
		defer func() {
			v.mu.Lock()
			v.waking = false
			v.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		if err := v.wakeUp(ctx, vin); err != nil {
			log := v.log.ERROR
			if errors.Is(err, api.ErrMustRetry) {
				log = v.log.DEBUG
			}
			log.Printf("wake-up: %v", err)
		}
	}()

	return nil
}

func (v *API) wakeUp(ctx context.Context, vin string) error {
	hash := requests.Sha256(vin)
	var status json.RawMessage
	if err := v.completeRequest(ctx, http.MethodGet,
		"vehicle/status?vin="+hash+"&vehStatusReqType=2", "", &status); err != nil {
		return fmt.Errorf("refresh: %w", err)
	}

	var chargeStatus requests.ChargeStatus
	if err := v.completeRequest(ctx, http.MethodGet,
		"vehicle/charging/mgmtData?vin="+hash, "", &chargeStatus); err != nil {
		return fmt.Errorf("charging data: %w", err)
	}

	// A fresh CAN response does not imply the charging controller is ready.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(15 * time.Second):
	}

	body, err := json.Marshal(struct {
		VIN                 string `json:"vin"`
		ChrgCtrlReq         int    `json:"chrgCtrlReq"`
		TboxEleccLckCtrlReq int    `json:"tboxEleccLckCtrlReq"`
		TboxV2XReq          int    `json:"tboxV2XReq"`
	}{VIN: hash, ChrgCtrlReq: 1})
	if err != nil {
		return err
	}

	var res requests.ChargingControl
	if err := v.completeRequest(ctx, http.MethodPost,
		"vehicle/charging/control", string(body), &res); err != nil {
		return fmt.Errorf("start charging: %w", err)
	}
	if res.ChrgCtrlResp != 1 || res.RvcReqSts != 2 {
		err := fmt.Errorf("start charging: chrgCtrlResp=%d, rvcReqSts=%d", res.ChrgCtrlResp, res.RvcReqSts)
		if res.RvcReqSts == 3 {
			return fmt.Errorf("%w: %w", err, api.ErrMustRetry)
		}
		return err
	}

	v.log.DEBUG.Printf("wake-up: start charging acknowledged (chrgCtrlDspCmd=%d, chrgCtrlResp=%d, rvcReqSts=%d)",
		res.ChrgCtrlDspCmd, res.ChrgCtrlResp, res.RvcReqSts)
	return nil
}

func (v *API) completeRequest(ctx context.Context, method, path, body string, result any) error {
	eventID := "0"
	for range 20 {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := v.identity.Token()
		if err != nil {
			return err
		}

		req, err := requests.CreateRequest(v.identity.baseUrl, path, method, body,
			request.JSONContent, token.AccessToken, eventID)
		if err != nil {
			return err
		}

		var res requests.Answer[json.RawMessage]
		next, err := v.doRequest(req.WithContext(ctx), &res, true)
		if eventID == "0" && next != "" && next != "0" {
			eventID = next
		}
		if err != nil && !errors.Is(err, api.ErrMustRetry) {
			return err
		}
		if err == nil && len(res.Data) != 0 && string(res.Data) != "null" {
			return json.Unmarshal(res.Data, result)
		}
		// Once accepted, polling and session renewal must retain the original event.
		if eventID == "0" && (err == nil || res.Code == 4) {
			return errors.New("missing event id")
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}

	return errors.New("response timed out")
}

// Status implements the /user/vehicles/<vin>/status api
func (v *API) Status(vin string) (requests.ChargeStatus, error) {
	var zero requests.ChargeStatus

	// return a pending background value once, or keep retrying while a poll runs
	if res, err, query := v.take(); !query {
		return res, err
	}

	token, err := v.identity.Token()
	if err != nil {
		return zero, err
	}

	path := "vehicle/charging/mgmtData?vin=" + requests.Sha256(vin)
	// get charging status of vehicle
	req, _ := requests.CreateRequest(
		v.identity.baseUrl,
		path,
		http.MethodGet,
		"",
		request.JSONContent,
		token.AccessToken,
		"")

	var res requests.Answer[requests.ChargeStatus]
	event_id, err := v.doRequest(req, &res, false)
	if err != nil {
		return zero, err
	}

	if event_id == "" {
		v.log.TRACE.Printf("answer without event id")
		return zero, api.ErrMustRetry
	}

	req, _ = requests.CreateRequest(
		v.identity.baseUrl,
		path,
		http.MethodGet,
		"",
		request.JSONContent,
		token.AccessToken,
		event_id)

	// answer not yet available, keep polling in the background
	if _, err = v.doRequest(req, &res, false); err == api.ErrMustRetry {
		v.mu.Lock()
		v.state = stateRunning
		v.mu.Unlock()
		v.log.TRACE.Printf("no answer yet, continuing in background")
		go v.repeatRequest(path, event_id)
		return zero, api.ErrMustRetry
	} else if err != nil {
		return zero, err
	}

	// fresh answer - returned directly, so it is consumed and not stored
	return res.Data, nil
}
