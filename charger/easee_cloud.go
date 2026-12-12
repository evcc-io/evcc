package charger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/philippseith/signalr"
	"golang.org/x/oauth2"
)

type easeeCloud struct {
	*request.Helper
	log           *util.Logger
	charger       string
	site, circuit int
	dispatcher    *easee.CommandDispatcher
}

func newEaseeCloud(log *util.Logger, charger string, timeout time.Duration) easeeCloud {
	helper := request.NewHelper(log)
	helper.Client.Timeout = timeout
	return easeeCloud{
		Helper:     helper,
		log:        log,
		charger:    charger,
		dispatcher: easee.NewCommandDispatcher(helper, log, timeout),
	}
}

func (c *easeeCloud) authenticate(user, password string) (oauth2.TokenSource, error) {
	ts, err := easee.TokenSource(c.log, user, password)
	if err != nil {
		return nil, err
	}
	c.Client.Transport = &oauth2.Transport{Source: ts, Base: c.Client.Transport}
	return ts, nil
}

func (c *easeeCloud) discoverCircuit() error {
	site, err := c.chargerSite(c.charger)
	if err != nil {
		return err
	}
	return c.determineCircuit(site)
}

func (c *easeeCloud) newStream(ctx context.Context, receiver any, connect func() (signalr.Connection, error), retry func() backoff.BackOff) (signalr.Client, error) {
	return signalr.NewClient(ctx,
		signalr.WithConnector(connect),
		signalr.WithBackoff(retry),
		signalr.WithReceiver(receiver),
		signalr.Logger(easee.SignalrLogger(c.log.TRACE), false),
	)
}

func (c *easeeCloud) connectStream(ctx context.Context, ts oauth2.TokenSource) (signalr.Connection, error) {
	tok, err := ts.Token()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, request.Timeout)
	defer cancel()

	return signalr.NewHTTPConnection(ctx, "https://streams.easee.com/hubs/chargers",
		signalr.WithHTTPClient(c.Client),
		signalr.WithHTTPHeaders(func() http.Header {
			return http.Header{
				"Authorization": []string{"Bearer " + tok.AccessToken},
			}
		}),
	)
}

func (c *easeeCloud) chargerSite(charger string) (easee.Site, error) {
	var res easee.Site
	uri := fmt.Sprintf("%s/chargers/%s/site", easee.API, charger)
	err := c.GetJSON(uri, &res)
	return res, err
}

func isTNGrid(gridType int) bool {
	switch gridType {
	case easee.PowerGridTN3Phase, easee.PowerGridTN2PhasePin234, easee.PowerGridTN1Phase:
		return true
	}
	return false
}

func (c *easeeCloud) chargerConfig(charger string) (res easee.ChargerConfig, err error) {
	uri := fmt.Sprintf("%s/chargers/%s/config", easee.API, charger)
	err = c.GetJSON(uri, &res)
	return res, err
}

func (c *easeeCloud) determineCircuit(site easee.Site) error {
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

// CommandResponse implements the signalr receiver
func (c *easeeCloud) CommandResponse(i json.RawMessage) {
	var res easee.SignalRCommandResponse
	if err := json.Unmarshal(i, &res); err != nil {
		c.log.ERROR.Printf("invalid message: %s %v", i, err)
		return
	}
	c.log.TRACE.Printf("CommandResponse %s: %+v", res.SerialNumber, res)
	c.dispatcher.Dispatch(res)
}

func (c *easeeCloud) setCircuitPhases(phases int) error {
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
	_, err := c.dispatcher.Send(uri, data)
	if err != nil {
		c.dispatcher.CancelOrphan(easee.CIRCUIT_MAX_CURRENT_P1)
	}
	return err
}

// writePhases reports whether charging must pause to apply the charger phase mode.
func (c *easeeCloud) writePhases(current, phases int) (bool, error) {
	if c.circuit != 0 {
		return false, c.setCircuitPhases(phases)
	}
	if phases == current {
		return true, nil
	}
	uri := fmt.Sprintf("%s/chargers/%s/settings", easee.API, c.charger)
	_, err := c.dispatcher.Send(uri, easee.ChargerSettings{PhaseMode: &phases})
	return err == nil, err
}
