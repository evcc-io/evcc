package service

import (
	"encoding/json"
	"net"
	"net/http"
	"sync"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/server/service"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/spf13/cast"
)

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /lat", getLatitude)
	mux.HandleFunc("GET /lon", getLongitude)
	mux.HandleFunc("GET /ip", getIP)

	service.Register("location", mux)
}

type IpApi struct {
	CountryCode string
	City        string
	Zip         string
	Lat         float64
	Lon         float64
	Query       net.IP
}

var ipLocation = sync.OnceValue(func() IpApi {
	var res IpApi
	log := util.NewLogger("main")
	if err := request.NewHelper(log).GetJSON("http://ip-api.com/json", &res); err != nil {
		log.ERROR.Printf("location: %v", err)
	}
	return res
})

// coordinates returns the site location, the ip based one if not set
func coordinates() types.Location {
	var site types.Location
	if err := settings.Json(keys.Location, &site); err == nil {
		return site
	}
	ip := ipLocation()
	return types.Location{Lat: ip.Lat, Lon: ip.Lon}
}

func getLatitude(w http.ResponseWriter, req *http.Request) {
	json.NewEncoder(w).Encode([]string{cast.ToString(coordinates().Lat)})
}

func getLongitude(w http.ResponseWriter, req *http.Request) {
	json.NewEncoder(w).Encode([]string{cast.ToString(coordinates().Lon)})
}

func getIP(w http.ResponseWriter, req *http.Request) {
	json.NewEncoder(w).Encode([]string{ipLocation().Query.String()})
}
