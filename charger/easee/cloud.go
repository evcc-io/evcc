package easee

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/philippseith/signalr"
	"golang.org/x/oauth2"
)

// Cloud provides authenticated requests and SignalR commands for an Easee charger.
type Cloud struct {
	*request.Helper
	log               *util.Logger
	Charger           string
	SiteID, CircuitID int
	Dispatcher        *CommandDispatcher
}

// NewCloud creates the shared cloud request client.
func NewCloud(log *util.Logger, charger string, timeout time.Duration) Cloud {
	helper := request.NewHelper(log)
	helper.Client.Timeout = timeout
	return Cloud{
		Helper:     helper,
		log:        log,
		Charger:    charger,
		Dispatcher: NewCommandDispatcher(helper, log, timeout),
	}
}

// Authenticate installs the account token source on the request client.
func (c *Cloud) Authenticate(user, password string) (oauth2.TokenSource, error) {
	ts, err := TokenSource(c.log, user, password)
	if err != nil {
		return nil, err
	}
	c.Client.Transport = &oauth2.Transport{Source: ts, Base: c.Client.Transport}
	return ts, nil
}

// DiscoverCircuit finds the charger circuit eligible for phase control.
func (c *Cloud) DiscoverCircuit() error {
	site, err := c.chargerSite(c.Charger)
	if err != nil {
		return err
	}
	return c.DetermineCircuit(site)
}

// NewStream creates a SignalR client with the supplied connector and retry policy.
func (c *Cloud) NewStream(ctx context.Context, receiver any, connect func() (signalr.Connection, error), retry func() backoff.BackOff) (signalr.Client, error) {
	return signalr.NewClient(ctx,
		signalr.WithConnector(connect),
		signalr.WithBackoff(retry),
		signalr.WithReceiver(receiver),
		signalr.Logger(SignalrLogger(c.log.TRACE), false),
	)
}

// ConnectStream opens an authenticated connection to the Easee SignalR hub.
func (c *Cloud) ConnectStream(ctx context.Context, ts oauth2.TokenSource) (signalr.Connection, error) {
	tok, err := ts.Token()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, request.Timeout)
	defer cancel()

	return signalr.NewHTTPConnection(ctx, "https://streams.com/hubs/chargers",
		signalr.WithHTTPClient(c.Client),
		signalr.WithHTTPHeaders(func() http.Header {
			return http.Header{
				"Authorization": []string{"Bearer " + tok.AccessToken},
			}
		}),
	)
}

func (c *Cloud) chargerSite(charger string) (Site, error) {
	var res Site
	uri := fmt.Sprintf("%s/chargers/%s/site", API, charger)
	err := c.GetJSON(uri, &res)
	return res, err
}

func isTNGrid(gridType int) bool {
	switch gridType {
	case PowerGridTN3Phase, PowerGridTN2PhasePin234, PowerGridTN1Phase:
		return true
	}
	return false
}

func (c *Cloud) chargerConfig(charger string) (res ChargerConfig, err error) {
	uri := fmt.Sprintf("%s/chargers/%s/config", API, charger)
	err = c.GetJSON(uri, &res)
	return res, err
}

// DetermineCircuit selects the circuit for a charger alone on a TN circuit.
func (c *Cloud) DetermineCircuit(site Site) error {
	config, err := c.chargerConfig(c.Charger)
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
			if charger.ID == c.Charger {
				c.SiteID = site.ID
				c.CircuitID = circuit.ID
				return nil
			}
		}
	}
	return nil
}

// CommandResponse implements the signalr receiver
func (c *Cloud) CommandResponse(i json.RawMessage) {
	var res SignalRCommandResponse
	if err := json.Unmarshal(i, &res); err != nil {
		c.log.ERROR.Printf("invalid message: %s %v", i, err)
		return
	}
	c.log.TRACE.Printf("CommandResponse %s: %+v", res.SerialNumber, res)
	c.Dispatcher.Dispatch(res)
}

func (c *Cloud) setCircuitPhases(phases int) error {
	uri := fmt.Sprintf("%s/sites/%d/circuits/%d/settings", API, c.SiteID, c.CircuitID)

	var res CircuitSettings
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

	data := CircuitSettings{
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
	c.Dispatcher.ExpectOrphan(CIRCUIT_MAX_CURRENT_P1)
	_, err := c.Dispatcher.Send(uri, data)
	if err != nil {
		c.Dispatcher.CancelOrphan(CIRCUIT_MAX_CURRENT_P1)
	}
	return err
}

// WritePhases reports whether charging must pause to apply the charger phase mode.
func (c *Cloud) WritePhases(current, phases int) (bool, error) {
	if c.CircuitID != 0 {
		return false, c.setCircuitPhases(phases)
	}
	if phases == current {
		return true, nil
	}
	uri := fmt.Sprintf("%s/chargers/%s/settings", API, c.Charger)
	_, err := c.Dispatcher.Send(uri, ChargerSettings{PhaseMode: &phases})
	return err == nil, err
}
