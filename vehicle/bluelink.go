package vehicle

// upstream: https://github.com/Hyundai-Kia-Connect/hyundai_kia_connect_api hyundai_kia_connect_api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/bluelink"
)

// upstream: https://github.com/Hacksore/bluelinky src
// https://github.com/Hyundai-Kia-Connect/hyundai_kia_connect_api/pull/353/files

// Bluelink is an api.Vehicle implementation
type Bluelink struct {
	*embed
	*bluelink.Provider
	implement.Caps
}

func init() {
	registry.AddCtx("kia", NewKiaFromConfig)
	registry.AddCtx("hyundai", NewHyundaiFromConfig)
	registry.AddCtx("genesis", NewGenesisFromConfig)
}

// NewHyundaiFromConfig creates a new vehicle
func NewHyundaiFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	// Decode region early so we can select the right config
	cc := struct {
		Region string
	}{
		Region: "Europe",
	}
	if region, ok := other["region"].(string); ok {
		cc.Region = strings.TrimSpace(region)
	}

	var settings bluelink.Config
	switch strings.ToLower(cc.Region) {
	case "europe", "":
		settings = bluelink.Config{
			URI:               "https://prd.eu-ccapi.hyundai.com:8080",
			CCSPServiceID:     "6d477c38-3ca4-4cf3-9557-2a1929a94654",
			CCSPServiceSecret: "KUy49XxPzLpLuoK0xhBC77W6VXhmtQR9iQhmIFjjoY4IpxsV",
			CCSPApplicationID: "014d2225-8495-4735-812d-2616334fd15d",
			Cfb:               "RFtoRq/vDXJmRndoZaZQyfOot7OrIqGVFj96iY2WL3yyH5Z/pUvlUhqmCxD2t+D65SQ=",
			BasicToken:        "NmQ0NzdjMzgtM2NhNC00Y2YzLTk1NTctMmExOTI5YTk0NjU0OktVeTQ5WHhQekxwTHVvSzB4aEJDNzdXNlZYaG10UVI5aVFobUlGampvWTRJcHhzVg==",
			PushType:          "GCM",
			LoginFormHost:     "https://idpconnect-eu.hyundai.com",
			Brand:             "hyundai",
			// OneApp/CCI login (bypasses the IDPConnect WAF block on the legacy
			// authorize endpoint, see vehicle/bluelink/cci.go)
			CCI: &bluelink.CCIConfig{
				OneAppClientID:       "4f4953b5-02e1-4dbc-8599-87e983ee1be5",
				OneAppRedirectURI:    "https://oneapp.hyundai.com/redirect",
				APIURL:               "https://cci-api-eu.hyundai.com",
				PackageID:            "com.hyundai.oneapp.eu",
				ClientName:           "hyundai",
				OSVersion:            "18.7",
				NotificationProvider: "APNS",
				// signing constants of the Android OneApp 1.4.0 build, they rotate with app releases
				FingerprintClientName: "HyundaiEU",
				FingerprintKey:        "OsZDfDuCyVX" + "yfqjCoA2JbX" + "2MrLpGwNBC",
				BrandLabel:            "Hyundai",
			},
		}
	case "australia", "new zealand":
		settings = bluelink.Config{
			URI:               bluelink.HyundaiAUBaseURI,
			CCSPServiceID:     bluelink.HyundaiAUCCSPServiceID,
			CCSPServiceSecret: "e6fbwHM32YNbhQl0pviaPp3rf4t3S6k91eceA3MJLdbdThCO",
			CCSPApplicationID: bluelink.HyundaiAUCCSPAppID,
			Cfb:               bluelink.HyundaiAUCfb,
			BasicToken:        bluelink.HyundaiAUBasicToken,
			PushType:          "GCM",
			LoginFormHost:     bluelink.HyundaiAUBaseURI,
			TokenURL:          "/api/v1/user/oauth2/token",
			Brand:             "hyundai",
			UseBasicAuth:      true,
		}
	default:
		return nil, fmt.Errorf("unknown region: %s", cc.Region)
	}

	return newBluelinkFromConfig(ctx, "hyundai", other, settings)
}

// NewKiaFromConfig creates a new vehicle
func NewKiaFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	settings := bluelink.Config{
		URI:               "https://prd.eu-ccapi.kia.com:8080",
		CCSPServiceID:     "fdc85c00-0a2f-4c64-bcb4-2cfb1500730a",
		CCSPServiceSecret: "secret",
		CCSPApplicationID: "a2b8469b-30a3-4361-8e13-6fceea8fbe74",
		Cfb:               "wLTVxwidmH8CfJYBWSnHD6E0huk0ozdiuygB4hLkM5XCgzAL1Dk5sE36d/bx5PFMbZs=",
		BasicToken:        "ZmRjODVjMDAtMGEyZi00YzY0LWJjYjQtMmNmYjE1MDA3MzBhOnNlY3JldA==",
		LoginFormHost:     "https://idpconnect-eu.kia.com",
		PushType:          "APNS",
		Brand:             "kia",
		// OneApp/CCI login (bypasses the IDPConnect WAF block on the legacy
		// authorize endpoint, see vehicle/bluelink/cci.go)
		CCI: &bluelink.CCIConfig{
			OneAppClientID:       "01b36c86-79e8-486c-8009-15f2ad88d670",
			OneAppRedirectURI:    "https://oneapp.kia.com/redirect",
			APIURL:               "https://cci-api-eu.kia.com",
			PackageID:            "com.kia.oneapp.eu",
			ClientName:           "kia",
			OSVersion:            "27",
			NotificationProvider: "IOS_APPSTORE",
			// signing constants of the Android OneApp 1.4.0 build, they rotate with app releases
			FingerprintClientName: "KiaEU",
			FingerprintKey:        "yb4Z1n2nlKe" + "ukNilE7QEdb" + "KB34nStPVa",
			BrandLabel:            "Kia",
		},
	}

	return newBluelinkFromConfig(ctx, "kia", other, settings)
}

// NewGenesisFromConfig creates a new vehicle
// Constants sourced from hyundai_kia_connect_api (KiaUvoApiEU.py, BRAND_GENESIS, Europe)
func NewGenesisFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	settings := bluelink.Config{
		URI:               "https://prd-eu-ccapi.genesis.com:443",
		CCSPServiceID:     "3020afa2-30ff-412a-aa51-d28fbe901e10",
		CCSPServiceSecret: "FKDdlef2ffdleFEweELFKERiLER2FED21sDdwdgQz6hFESE3",
		CCSPApplicationID: "f11f2b86-e0e7-4851-90df-5600b01d8b70",
		Cfb:               "RFtoRq/vDXJmRndoZaZQyYo3/qFLtVReW8P7utRPcc0ZxOzOELm9mexvviBk/qqIp4A=",
		BasicToken:        "MzAyMGFmYTItMzBmZi00MTJhLWFhNTEtZDI4ZmJlOTAxZTEwOkZLRGRsZWYyZmZkbGVGRXdlRUxGS0VSaUxFUjJGRUQyMXNEZHdkZ1F6NmhGRVNFMw==",
		PushType:          "GCM",
		LoginFormHost:     "https://idpconnect-eu.genesis.com",
		Brand:             "genesis",
		// OneApp/CCI login (Genesis EU is WAF-blocked the same way as Kia/Hyundai,
		// see hyundai_kia_connect_api#1278 — blocked by client_id, not by port)
		CCI: &bluelink.CCIConfig{
			OneAppClientID:       "50e3b8b0-ced5-43b7-8a42-f86ac92fe50e",
			OneAppRedirectURI:    "https://oneapp.genesis.com/redirect",
			APIURL:               "https://cci-api-eu.genesis.com",
			PackageID:            "com.genesis.oneapp.eu",
			ClientName:           "genesis",
			OSVersion:            "18.7",
			NotificationProvider: "APNS",
			// signing constants of the Android OneApp 1.4.0 build, they rotate with app releases
			FingerprintClientName: "GenesisEU",
			FingerprintKey:        "SGcyufLERcZ" + "g8d7THY41KO" + "8l1fHRfZZb",
			BrandLabel:            "Genesis",
		},
	}

	return newBluelinkFromConfig(ctx, "genesis", other, settings)
}

// newBluelinkFromConfig creates a new Vehicle
func newBluelinkFromConfig(ctx context.Context, brand string, other map[string]any, settings bluelink.Config) (api.Vehicle, error) {
	cc := struct {
		embed          `mapstructure:",squash"`
		User, Password string
		VIN, PIN       string
		Language       string
		Region         string
		Expiry         time.Duration
		Cache          time.Duration
	}{
		Language: "en",
		Expiry:   expiry,
		Cache:    interval,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	log := util.LoggerFromContext(ctx, brand).Redact(cc.User, cc.Password, cc.VIN, cc.PIN)
	identity, err := bluelink.LoginIdentity(log, settings, cc.User, cc.Password, cc.Language, brand)
	if err != nil {
		return nil, err
	}

	api := bluelink.NewAPI(log, settings.URI, identity.Request)

	vehicle, err := ensureVehicleEx(
		cc.VIN, api.Vehicles,
		func(v bluelink.Vehicle) (string, error) {
			return v.VIN, nil
		},
	)
	if err != nil {
		return nil, err
	}

	v := &Bluelink{
		embed:    &cc.embed,
		Provider: bluelink.NewProvider(api, vehicle, cc.Cache),
		Caps:     implement.New(),
	}

	// CCS2 vehicles need the PIN for start/stop
	if cc.PIN != "" || vehicle.CcuCCS2ProtocolSupport == 0 {
		implement.Has(v, implement.ChargeController(func(enable bool) error {
			return api.ChargeEnable(identity, vehicle, cc.PIN, enable)
		}))
	}

	// Try to fetch battery capacity from vehicle if the user didn't provide one in the configuration
	var capacity float64 = 0
	if v.Capacity_ == 0 {
		capacity = fetchVehicleCapacity(api, vehicle, capacity)
	}

	v.fromVehicle(vehicle.VehicleName, capacity)

	return v, nil
}

func fetchVehicleCapacity(api *bluelink.API, vehicle bluelink.Vehicle, capacity float64) float64 {
	if res, err := api.StatusLatest(vehicle); err == nil {
		capacity, _ = res.Capacity()
	}
	return capacity
}
