package ssdp

import (
	"fmt"
	"strings"
)

// The Stellantis "2.0" apps (Jeep 2.0, MyPeugeot 2.0, ...) log in through ForgeRock AM and the
// Stellantis Central Login Page (Gigya) and read vehicle data from the SSDP gateway.
// The values below are shared by all brands and published in the apps.
// See https://github.com/hass-uconnect/py-stellantis-ssdp (Apache-2.0) for the research.
const (
	idpURL      = "https://idpcvs.stellantis.com"
	realm       = "clientsB2CStellantis"
	gigyaURL    = "https://loginglobal.stellantis.com"
	gigyaAPIKey = "4_RW75yLP747IEThatXNdPhg"
	clpDomain   = "identity.stellantis.com"

	cvsClientID   = "ab36a484da426b123aaa0dafb1a25a6a"
	oauthClientID = "0fb84b09-0201-445c-a2f3-25b03cf02aa5"
	oauthSecret   = "92e511c89b4aa1e33ff22f9c5f1e676c"
	oauthScope    = "openid profile email implied_consent"

	BaseURL       = "https://apic-token-eu.ssdp.stellantis.com/iov-prod/extra/apim-customer/apim-b2c/v1"
	gatewayID     = "7f6ba14360bbbfc4eea9dcd1765c28fc"
	gatewaySecret = "e09363689c8ea6447c4bd45c7ae5e7ab"
)

// Brand is a brand with a "2.0" app
type Brand struct {
	Code      string // brand code of the login and of the redirect scheme
	App       string // application name shown on the login page
	LoginSite string // brand login page
}

// Brands are the supported brands. Only Jeep was verified with a real account.
var Brands = map[string]Brand{
	"jeep":     {"JE", "myJeep", "jeep"},
	"peugeot":  {"AP", "myPeugeot", "peugeot"},
	"citroen":  {"AC", "myCitroen", "citroen"},
	"opel":     {"OP", "myOpel", "opel"},
	"vauxhall": {"VX", "myVauxhall", "vauxhall"},
	"lancia":   {"LA", "myLancia", "lancia"},
}

// LookupBrand returns the brand for its name
func LookupBrand(name string) (Brand, error) {
	b, ok := Brands[strings.ToLower(name)]
	if !ok {
		return Brand{}, fmt.Errorf("unknown brand: %s", name)
	}
	return b, nil
}

func (b Brand) scheme() string {
	return "sp4" + strings.ToLower(b.Code)
}

func (b Brand) redirectURI() string {
	return b.scheme() + "://oauth2redirect/"
}

func (b Brand) loginPage() string {
	return fmt.Sprintf("https://%s.%s/", b.LoginSite, clpDomain)
}
