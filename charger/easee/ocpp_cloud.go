package easee

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/philippseith/signalr"
)

// PhaseCloud tracks cloud phase settings for a charger controlled over OCPP.
type PhaseCloud struct {
	Cloud
	stream signalr.Client

	mux                   sync.RWMutex
	streamConnected       bool
	obsTime               map[ObservationID]time.Time
	phaseMode             int
	dynamicCircuitCurrent [3]float64
}

// NewPhaseCloud starts the Easee phase observation stream.
func NewPhaseCloud(ctx context.Context, log *util.Logger, user, password, charger string) (*PhaseCloud, error) {
	c := &PhaseCloud{
		Cloud:   NewCloud(log, charger, request.Timeout),
		obsTime: make(map[ObservationID]time.Time),
	}
	ts, err := c.Authenticate(user, password)
	if err != nil {
		return nil, err
	}
	if err := c.DiscoverCircuit(); err != nil {
		return nil, err
	}

	client, err := c.NewStream(ctx, c, func() (signalr.Connection, error) {
		return c.ConnectStream(ctx, ts)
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
func (c *PhaseCloud) ProductUpdate(raw json.RawMessage) {
	var obs Observation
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
	case PHASE_MODE:
		mode, err := strconv.Atoi(obs.Value)
		if err != nil {
			return
		}
		c.phaseMode = mode
	case DYNAMIC_CIRCUIT_CURRENT_P1, DYNAMIC_CIRCUIT_CURRENT_P2, DYNAMIC_CIRCUIT_CURRENT_P3:
		current, err := strconv.ParseFloat(obs.Value, 64)
		if err != nil {
			return
		}
		c.dynamicCircuitCurrent[obs.ID-DYNAMIC_CIRCUIT_CURRENT_P1] = current
	default:
		return
	}
	c.obsTime[obs.ID] = obs.Timestamp
}

func (c *PhaseCloud) subscribe(ctx context.Context, client signalr.Client) {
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
				case err := <-client.Send("SubscribeWithCurrentState", c.Charger, true):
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

// SwitchPhases writes cloud settings and calls pause for charger-level changes.
func (c *PhaseCloud) SwitchPhases(phases int, pause func() error) error {
	c.mux.RLock()
	phaseMode := c.phaseMode
	c.mux.RUnlock()
	if pauseRequired, err := c.WritePhases(phaseMode, phases); err != nil || !pauseRequired {
		return err
	}
	return pause()
}

// PhaseState reports cloud settings only after the current subscription has replayed them.
func (c *PhaseCloud) PhaseState() (int, bool) {
	c.mux.RLock()
	defer c.mux.RUnlock()
	if !c.streamConnected {
		return 0, false
	}
	if c.CircuitID == 0 {
		_, seen := c.obsTime[PHASE_MODE]
		if c.phaseMode == 1 || c.phaseMode == 3 {
			return c.phaseMode, seen
		}
		return 0, seen
	}
	for _, id := range []ObservationID{DYNAMIC_CIRCUIT_CURRENT_P1, DYNAMIC_CIRCUIT_CURRENT_P2, DYNAMIC_CIRCUIT_CURRENT_P3} {
		if _, seen := c.obsTime[id]; !seen {
			return 0, false
		}
	}
	currents := c.dynamicCircuitCurrent
	if currents[0] > 0 && currents[1] == 0 && currents[2] == 0 {
		return 1, true
	}
	if currents[0] > 0 && currents[1] > 0 && currents[2] > 0 {
		return 3, true
	}
	return 0, true
}

// WaitClosed waits for the underlying SignalR stream to close.
func (c *PhaseCloud) WaitClosed(ctx context.Context) error {
	return <-c.stream.WaitForState(ctx, signalr.ClientClosed)
}

// CircuitControlled reports whether phase changes use circuit current limits.
func (c *PhaseCloud) CircuitControlled() bool {
	return c.CircuitID != 0
}
