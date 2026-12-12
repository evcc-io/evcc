package charger

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/philippseith/signalr"
)

type easeeOCPPCloud struct {
	easeeCloud
	stream signalr.Client

	mux                   sync.RWMutex
	streamConnected       bool
	obsTime               map[easee.ObservationID]time.Time
	phaseMode             int
	dynamicCircuitCurrent [3]float64
}

func newEaseeOCPPCloud(ctx context.Context, log *util.Logger, user, password, charger string) (*easeeOCPPCloud, error) {
	c := &easeeOCPPCloud{
		easeeCloud: newEaseeCloud(log, charger, request.Timeout),
		obsTime:    make(map[easee.ObservationID]time.Time),
	}
	ts, err := c.authenticate(user, password)
	if err != nil {
		return nil, err
	}
	if err := c.discoverCircuit(); err != nil {
		return nil, err
	}

	client, err := c.newStream(ctx, c, func() (signalr.Connection, error) {
		return c.connectStream(ctx, ts)
	}, func() backoff.BackOff {
		return backoff.NewExponentialBackOff(backoff.WithMaxElapsedTime(0), backoff.WithMaxInterval(time.Minute))
	})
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

func (c *easeeOCPPCloud) switchPhases(phases int, pause func() error) error {
	if c.circuit != 0 {
		return c.setCircuitPhases(phases)
	}
	c.mux.RLock()
	phaseMode := c.phaseMode
	c.mux.RUnlock()
	if err := c.setChargerPhaseMode(phaseMode, phases); err != nil {
		return err
	}
	return pause()
}
