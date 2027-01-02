package niu

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/evcc-io/evcc/api"
	"golang.org/x/oauth2"
)

const (
	AuthURI = "https://account-fk.niu.com"
	ApiURI  = "https://app-api-fk.niu.com"

	// UserAgent of the NIU app, the v5 api fails without it
	UserAgent = "manager/4.10.4 (android; IN2020 11);lang=en-US;clientIdentifier=Overseas;timezone=UTC;model=IN2020;deviceName=IN2020;ostype=android"
)

// https://account-fk.niu.com/v3/api/oauth2/token?account=<NiuUser>&app_id=niu_8xt1afu6&grant_type=password&password=<MD5PasswordHash>&scope=base
type Token oauth2.Token

// UnmarshalJSON decodes the token api response
func (t *Token) UnmarshalJSON(data []byte) error {
	var res struct {
		Data struct {
			Token *struct {
				oauth2.Token
				RefreshTokenExpiresIn int64 `json:"refresh_token_expires_in,omitempty"`
				TokenExpiresIn        int64 `json:"token_expires_in,omitempty"`
			}
			Desc string
		}
	}

	err := json.Unmarshal(data, &res)
	if err == nil {
		if res.Data.Token == nil {
			if msg := res.Data.Desc; msg != "" {
				return errors.New(msg)
			}
			return api.ErrMissingToken
		}

		(*t) = (Token)(res.Data.Token.Token)

		if res.Data.Token.Expiry.IsZero() && res.Data.Token.TokenExpiresIn != 0 {
			t.Expiry = time.Unix(res.Data.Token.TokenExpiresIn, 0)
		}
	}

	return err
}

// Response is the Niu motor_data api response
// https://app-api-fk.niu.com/v5/scooter/motor_data/index_info?sn=<ScooterSerialNumber>
type Response struct {
	Data struct {
		IsCharging  int   `json:"isCharging,omitempty"`
		IsConnected bool  `json:"isConnected,omitempty"`
		Timestamp   int64 `json:"time,omitempty"`
		Batteries   struct {
			CompartmentA struct {
				BatteryCharging int64 `json:"batteryCharging,omitempty"`
			} `json:"compartmentA"`
		}
		// LeftTime         float32 `json:"leftTime,omitempty"`
		EstimatedMileage int64 `json:"estimatedMileage,omitempty"`

		// overallTally
		TotalMileage float64 `json:"totalMileage,omitempty"`
	}
}
