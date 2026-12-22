package service

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/plugin/sma"
	"github.com/evcc-io/evcc/server/service"
	"github.com/evcc-io/evcc/util"
	"gitlab.com/bboehmke/sunny"
	"golang.org/x/sync/singleflight"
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

type speedwireEntry struct {
	values    map[sunny.ValueID]any
	timestamp time.Time
}

var (
	speedwireGroup singleflight.Group
	speedwireMu    sync.Mutex
	speedwireCache = make(map[string]speedwireEntry)
)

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
	values, err := speedwireValues(query.Interface, query.URI, cmp.Or(query.Password, "0000"))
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

// speedwireValues shares one login between the parallel requests of a form,
// as each logout may end the session of the others
func speedwireValues(iface, uri, password string) (map[sunny.ValueID]any, error) {
	key := strings.Join([]string{iface, uri, password}, "\x00")

	res, err, _ := speedwireGroup.Do(key, func() (any, error) {
		speedwireMu.Lock()
		entry, ok := speedwireCache[key]
		speedwireMu.Unlock()
		if ok && time.Since(entry.timestamp) < cacheTTL {
			return entry.values, nil
		}

		discoverer, err := sma.GetDiscoverer(iface)
		if err != nil {
			return nil, err
		}

		values, err := discoverer.ReadValues(uri, password)
		if err != nil {
			return nil, err
		}

		speedwireMu.Lock()
		speedwireCache[key] = speedwireEntry{values: values, timestamp: time.Now()}
		speedwireMu.Unlock()

		return values, nil
	})
	if err != nil {
		return nil, err
	}

	return res.(map[sunny.ValueID]any), nil
}
