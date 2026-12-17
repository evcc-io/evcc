package vehicle

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/jlr/datahub"
)

// JLRDatahub is an api.Vehicle implementation for Jaguar and Land Rover cars
// using the JLR Data Hub (EU Data Act) streaming interface
type JLRDatahub struct {
	*embed
	*datahub.Provider
}

func init() {
	registry.AddCtx("jlr-datahub", NewJLRDatahubFromConfig)
}

// NewJLRDatahubFromConfig creates a new vehicle
func NewJLRDatahubFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed                                 `mapstructure:",squash"`
		ClientID, PrivateKey, AccountID, User string
		VIN                                   string
	}{}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.ClientID == "" || cc.PrivateKey == "" || cc.AccountID == "" {
		return nil, api.ErrMissingCredentials
	}

	// the portal shows the client id as streaming username
	if cc.User == "" {
		cc.User = cc.ClientID
	}

	if cc.VIN == "" {
		return nil, errors.New("missing vin")
	}
	cc.VIN = strings.ToUpper(cc.VIN)

	key, err := datahub.ParsePrivateKey(cc.PrivateKey)
	if err != nil {
		return nil, err
	}

	// values are pushed by the vehicle, reading them costs no api requests
	if !slices.Contains(cc.Features_, api.Streaming) {
		cc.Features_ = append(cc.Features_, api.Streaming)
	}

	log := util.NewLogger("jlr-datahub").Redact(cc.ClientID, cc.AccountID, cc.User, cc.VIN)

	ts := datahub.NewIdentity(log, cc.ClientID, key)
	conn := datahub.NewConnector(log, ts, cc.ClientID, cc.AccountID, cc.User)

	v := &JLRDatahub{
		embed:    &cc.embed,
		Provider: datahub.NewProvider(ctx, conn, cc.VIN),
	}

	return v, nil
}
