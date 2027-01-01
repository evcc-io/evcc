package mercedes

import (
	"fmt"
	"net/http"
	"sync"
	"uuid"
)

// Helper provides utility primitives
type Helper struct {
	*http.Client
}

var (
	mu         sync.Mutex
	identities = make(map[string]*Identity)
)

func getInstance(subject string) *Identity {
	v := identities[subject]
	return v
}

func addInstance(subject string, identity *Identity) {
	identities[subject] = identity
}

const (
	BffUriEMEA                 = "https://bff.emea-prod.mobilesdk.mercedes-benz.com"
	WidgetUriEMEA              = "https://widget.emea-prod.mobilesdk.mercedes-benz.com"
	BffUriAPAC                 = "https://bff.amap-prod.mobilesdk.mercedes-benz.com"
	WidgetUriAPAC              = "https://widget.amap-prod.mobilesdk.mercedes-benz.com"
	BffUriNORAM                = "https://bff.amap-prod.mobilesdk.mercedes-benz.com"
	WidgetUriNORAM             = "https://widget.amap-prod.mobilesdk.mercedes-benz.com"
	IdUri                      = "https://id.mercedes-benz.com"
	RisApplicationVersionEMEA  = "1.73.0"
	RisSdkVersionEMEA          = "4.20.1"
	RisApplicationVersionAPAC  = "1.71.0"
	RisSdkVersionAPAC          = "4.20.1"
	RisApplicationVersionNORAM = "3.71.0"
	RisSdkVersionNORAM         = "4.20.1"
	RisOsVersion               = "26.3"
	RisOsName                  = "ios"
	XApplicationNameEMEA       = "mycar-store-ece"
	XApplicationNameAPAC       = "mycar-store-ap"
	XApplicationNameNORAM      = "mycar-store-us"
	UserAgent                  = "MyCar/%s (com.daimler.ris.mercedesme.%s.ios; %s %s) Alamofire/5.4.0"
	UserAgentAPAC              = "mycar-store-ap v%s, %s %s, SDK %s"
	PushUserAgentEMEA          = "Mercedes-Benz/3044 CFNetwork/3860.400.22 Darwin/25.3.0"
	PushUserAgentNORAM         = "mycar-store-us v%s, %s %s, SDK %s"
	Locale                     = "en-GB"
	CountryCode                = "EN"
)

func getBffUri(region string) string {
	switch region {
	case "EMEA":
		return BffUriEMEA
	case "APAC":
		return BffUriAPAC
	case "NORAM":
		return BffUriNORAM
	}
	return BffUriEMEA
}

func getWidgetUri(region string) string {
	switch region {
	case "EMEA":
		return WidgetUriEMEA
	case "APAC":
		return WidgetUriAPAC
	case "NORAM":
		return WidgetUriNORAM
	}
	return WidgetUriEMEA
}

func mbheaders(includeAuthServerHeader bool, region string) map[string]string {
	headers := map[string]string{
		"Ris-Os-Name":     RisOsName,
		"Ris-Os-Version":  RisOsVersion,
		"X-Locale":        Locale,
		"X-Trackingid":    uuid.New().String(),
		"X-Sessionid":     uuid.New().String(),
		"Content-Type":    "application/json",
		"Accept-Language": "en-GB",
		"Accept":          "*/*",
	}

	switch region {
	case "EMEA":
		headers["Ris-Sdk-Version"] = RisSdkVersionEMEA
		headers["Ris-Application-Version"] = RisApplicationVersionEMEA
		headers["X-Applicationname"] = XApplicationNameEMEA
		headers["User-Agent"] = fmt.Sprintf(UserAgent, RisApplicationVersionEMEA, "ece", RisOsName, RisOsVersion)
	case "APAC":
		headers["Ris-Sdk-Version"] = RisSdkVersionAPAC
		headers["Ris-Application-Version"] = RisApplicationVersionAPAC
		headers["X-Applicationname"] = XApplicationNameAPAC
		headers["User-Agent"] = fmt.Sprintf(UserAgentAPAC, RisApplicationVersionAPAC, RisOsName, RisOsVersion, RisSdkVersionAPAC)
	case "NORAM":
		headers["Ris-Sdk-Version"] = RisSdkVersionNORAM
		headers["Ris-Application-Version"] = RisApplicationVersionNORAM
		headers["X-Applicationname"] = XApplicationNameNORAM
		headers["User-Agent"] = fmt.Sprintf(UserAgent, RisApplicationVersionNORAM, "ece", RisOsName, RisOsVersion)
	}

	if includeAuthServerHeader {
		headers["Stage"] = "prod"
		headers["X-Device-Id"] = uuid.New().String()
		headers["X-Request-Id"] = uuid.New().String()
		headers["Content-Type"] = "application/x-www-form-urlencoded"
	}

	return headers
}

// defaultHeaders adds headers unless the request already defines them
func defaultHeaders(headers map[string]string) func(*http.Request) error {
	return func(req *http.Request) error {
		for k, v := range headers {
			if req.Header.Get(k) == "" {
				req.Header.Set(k, v)
			}
		}
		return nil
	}
}
