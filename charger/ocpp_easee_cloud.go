package charger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/philippseith/signalr"
	"golang.org/x/oauth2"
)

type easeeOCPPCloud struct {
	*request.Helper
	log           *util.Logger
	charger       string
	site, circuit int
	dispatcher    *easee.CommandDispatcher
	stream        signalr.Client

	mux                   sync.RWMutex
	streamConnected       bool
	obsTime               map[easee.ObservationID]time.Time
	phaseMode             int
	dynamicCircuitCurrent [3]float64
}

func newEaseeOCPPCloud(ctx context.Context, log *util.Logger, user, password, charger string) (*easeeOCPPCloud, error) {
	ts, err := easee.TokenSource(log, user, password)
	if err != nil {
		return nil, err
	}

	c := &easeeOCPPCloud{
		Helper:  request.NewHelper(log),
		log:     log,
		charger: charger,
		obsTime: make(map[easee.ObservationID]time.Time),
	}
	c.Client.Timeout = request.Timeout
	c.Client.Transport = &oauth2.Transport{Source: ts, Base: c.Client.Transport}
	c.dispatcher = easee.NewCommandDispatcher(c.Helper, log, request.Timeout)

	site, err := c.chargerSite(charger)
	if err != nil {
		return nil, err
	}
	if err := c.determineCircuit(site); err != nil {
		return nil, err
	}

	client, err := signalr.NewClient(ctx,
		signalr.WithConnector(func() (signalr.Connection, error) {
			token, err := ts.Token()
			if err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(ctx, request.Timeout)
			defer cancel()
			return signalr.NewHTTPConnection(ctx, "https://streams.easee.com/hubs/chargers",
				signalr.WithHTTPClient(c.Client),
				signalr.WithHTTPHeaders(func() http.Header {
					return http.Header{"Authorization": {"Bearer " + token.AccessToken}}
				}),
			)
		}),
		signalr.WithBackoff(func() backoff.BackOff {
			return backoff.NewExponentialBackOff(backoff.WithMaxElapsedTime(0), backoff.WithMaxInterval(time.Minute))
		}),
		signalr.WithReceiver(c),
		signalr.Logger(easee.SignalrLogger(log.TRACE), false),
	)
	if err != nil {
		return nil, err
	}
	c.stream = client
	c.subscribe(ctx, client)
	client.Start()
	return c, nil
}

// ProductUpdate records phase observations from the current cloud subscription.
func (c *easeeOCPPCloud) ProductUpdate(raw json.RawMessage) {
	var obs easee.Observation
	if err := json.Unmarshal(raw, &obs); err != nil {
		c.log.ERROR.Printf("invalid observation: %v", err)
		return
	}

	c.mux.Lock()
	defer c.mux.Unlock()
	if !c.streamConnected || c.obsTime[obs.ID].After(obs.Timestamp) {
		return
	}

	switch obs.ID {
	case easee.PHASE_MODE:
		mode, err := strconv.Atoi(obs.Value)
		if err != nil {
			return
		}
		c.phaseMode = mode
	case easee.DYNAMIC_CIRCUIT_CURRENT_P1, easee.DYNAMIC_CIRCUIT_CURRENT_P2, easee.DYNAMIC_CIRCUIT_CURRENT_P3:
		current, err := strconv.ParseFloat(obs.Value, 64)
		if err != nil {
			return
		}
		c.dynamicCircuitCurrent[obs.ID-easee.DYNAMIC_CIRCUIT_CURRENT_P1] = current
	default:
		return
	}
	c.obsTime[obs.ID] = obs.Timestamp
}

func (c *easeeOCPPCloud) chargerSite(charger string) (easee.Site, error) {
	var res easee.Site
	uri := fmt.Sprintf("%s/chargers/%s/site", easee.API, charger)
	err := c.GetJSON(uri, &res)
	return res, err
}

func (c *easeeOCPPCloud) chargerConfig(charger string) (res easee.ChargerConfig, err error) {
	uri := fmt.Sprintf("%s/chargers/%s/config", easee.API, charger)
	err = c.GetJSON(uri, &res)
	return res, err
}

func (c *easeeOCPPCloud) determineCircuit(site easee.Site) error {
	config, err := c.chargerConfig(c.charger)
	if err != nil {
		return fmt.Errorf("charger config unavailable: %w", err)
	}
	if !isTNGrid(config.DetectedPowerGridType) {
		return nil
	}
	for _, circuit := range site.Circuits {
		if len(circuit.Chargers) > 1 {
			continue
		}
		for _, charger := range circuit.Chargers {
			if charger.ID == c.charger {
				c.site = site.ID
				c.circuit = circuit.ID
				return nil
			}
		}
	}
	return nil
}

func (c *easeeOCPPCloud) subscribe(ctx context.Context, client signalr.Client) {
	stateC := make(chan signalr.ClientState, 1)
	stopObserving := client.ObserveStateChanged(stateC)

	go func() {
		defer stopObserving()
		defer func() {
			c.mux.Lock()
			c.streamConnected = false
			c.mux.Unlock()
		}()
		for {
			var state signalr.ClientState
			select {
			case <-ctx.Done():
				return
			case next, ok := <-stateC:
				if !ok {
					return
				}
				state = next
			}
			c.mux.Lock()
			c.streamConnected = state == signalr.ClientConnected
			clear(c.obsTime)
			c.mux.Unlock()
			if state == signalr.ClientConnected {
				select {
				case err := <-client.Send("SubscribeWithCurrentState", c.charger, true):
					if err != nil {
						c.log.ERROR.Printf("SubscribeWithCurrentState: %v", err)
					}
				case <-ctx.Done():
					return
				}
			}
		}
	}()
}

// CommandResponse dispatches cloud acknowledgements to pending phase commands.
func (c *easeeOCPPCloud) CommandResponse(i json.RawMessage) {
	var res easee.SignalRCommandResponse
	if err := json.Unmarshal(i, &res); err != nil {
		c.log.ERROR.Printf("invalid message: %s %v", i, err)
		return
	}
	c.log.TRACE.Printf("CommandResponse %s: %+v", res.SerialNumber, res)
	c.dispatcher.Dispatch(res)
}

func (c *easeeOCPPCloud) switchPhases(phases int, pause func() error) error {
	var err error
	if c.circuit != 0 {
		// circuit level
		uri := fmt.Sprintf("%s/sites/%d/circuits/%d/settings", easee.API, c.site, c.circuit)

		var res easee.CircuitSettings
		if err := c.GetJSON(uri, &res); err != nil {
			return err
		}

		if res.MaxCircuitCurrentP1 == nil || res.MaxCircuitCurrentP2 == nil || res.MaxCircuitCurrentP3 == nil {
			return errors.New("MaxCircuitCurrent must not be nil")
		}

		var zero float64
		max1 := *res.MaxCircuitCurrentP1
		max2 := *res.MaxCircuitCurrentP2
		max3 := *res.MaxCircuitCurrentP3

		data := easee.CircuitSettings{
			DynamicCircuitCurrentP1: &max1,
			DynamicCircuitCurrentP2: &zero,
			DynamicCircuitCurrentP3: &zero,
		}

		if phases > 1 {
			data.DynamicCircuitCurrentP2 = &max2
			data.DynamicCircuitCurrentP3 = &max3
		}

		// Register before POST so the SignalR CommandResponse that the Easee
		// cloud sends on HTTP 200 (sync) responses is silently consumed rather
		// than logged as rogue. On error we undo the registration.
		c.dispatcher.ExpectOrphan(easee.CIRCUIT_MAX_CURRENT_P1)
		_, err = c.dispatcher.Send(uri, data)
		if err != nil {
			c.dispatcher.CancelOrphan(easee.CIRCUIT_MAX_CURRENT_P1)
		}
	} else {
		// charger level: phaseMode 1 and 3 lock the phases, 2 would leave them to the charger
		// change phaseMode only if necessary
		c.mux.RLock()
		phaseMode := c.phaseMode
		c.mux.RUnlock()
		if phases != phaseMode {
			data := easee.ChargerSettings{
				PhaseMode: &phases,
			}

			uri := fmt.Sprintf("%s/chargers/%s/settings", easee.API, c.charger)

			if _, err = c.dispatcher.Send(uri, data); err != nil {
				return err
			}
		}
		// disable charger to activate changed settings (loadpoint will reenable it)
		err = pause()
	}

	return err
}
