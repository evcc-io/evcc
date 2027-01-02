package mercedes

var Regions = map[string]string{
	"apac":  "Asia-Pacific",
	"ece":   "ECE",
	"noram": "North-America",
}

type PinRequest struct {
	EmailOrPhoneNumber string `json:"emailOrPhoneNumber"`
	CountryCode        string `json:"countryCode"`
	Nonce              string `json:"nonce"`
}

type PinResponse struct {
	IsEmail  bool   `json:"isEmail"`
	UserName string `json:"username"`
}

type VehiclesResponse struct {
	AssignedVehicles []Vehicle
	Fleets           []struct {
		BookedVehicles []Vehicle
	}
}

type Vehicle struct {
	Fin string
	Vin string
}
