package service

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"

	"github.com/evcc-io/evcc/plugin/sma"
	"github.com/evcc-io/evcc/server/service"
	"github.com/evcc-io/evcc/util"
	"gitlab.com/bboehmke/sunny"
)

// SpeedwireQuery combines SMA Speedwire connection, value and additional parameters
type SpeedwireQuery struct {
	URI        string
	Password   string
	Interface  string
	Value      string  // sunny value name, e.g. BatteryCapacity
	Scale      float64 // scaling factor
	ResultType string  // type cast (int, float, string)
}

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /read", speedwireRead)

	service.Register("speedwire", mux)
}

// speedwireRead reads a value from an SMA device based on URL parameters
// Returns single value as array (for UI compatibility)
func speedwireRead(w http.ResponseWriter, req *http.Request) {
	cc := make(map[string]any)
	for k := range req.URL.Query() {
		cc[k] = req.URL.Query().Get(k)
	}

	query := SpeedwireQuery{
		Scale: 1.0,
	}

	if err := util.DecodeOther(cc, &query); err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	if query.URI == "" || query.Value == "" {
		jsonError(w, http.StatusBadRequest, errors.New("uri and value parameters are required"))
		return
	}

	id, err := sunny.ValueIDString(query.Value)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err)
		return
	}

	// same default password as the sma meter
	discoverer, err := sma.GetDiscoverer(query.Interface)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err)
		return
	}

	values, err := discoverer.ReadValues(query.URI, cmp.Or(query.Password, "0000"))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err)
		return
	}

	value, ok := values[id]
	if !ok {
		jsonError(w, http.StatusInternalServerError, fmt.Errorf("value not available: %s", query.Value))
		return
	}

	jsonWrite(w, []string{toString(query.Scale*sma.AsFloat(value), query.ResultType)})
}
