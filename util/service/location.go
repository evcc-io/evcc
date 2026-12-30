package service

import (
	"encoding/json"
	"net/http"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/server/service"
	"github.com/spf13/cast"
)

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /lat", getLatitude)
	mux.HandleFunc("GET /lon", getLongitude)

	service.Register("location", mux)
}

// siteCoordinate returns the selected coordinate of the site location, empty if not set
func siteCoordinate(coordinate func(types.Location) float64) []string {
	var site types.Location
	if err := settings.Json(keys.Location, &site); err != nil {
		return []string{}
	}
	return []string{cast.ToString(coordinate(site))}
}

func getLatitude(w http.ResponseWriter, req *http.Request) {
	json.NewEncoder(w).Encode(siteCoordinate(func(l types.Location) float64 { return l.Lat }))
}

func getLongitude(w http.ResponseWriter, req *http.Request) {
	json.NewEncoder(w).Encode(siteCoordinate(func(l types.Location) float64 { return l.Lon }))
}
