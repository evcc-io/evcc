package par14a

import (
	"encoding/json"
	"net/http"

	"github.com/evcc-io/evcc/server/service"
)

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /operators", getOperators)
	mux.HandleFunc("GET /zones", getZones)

	service.Register("par14a", mux)
}

func getOperators(w http.ResponseWriter, req *http.Request) {
	res := []service.Option{}

	if data, err := Load(); err == nil {
		for _, op := range data.Operators {
			if op.Module3 != nil {
				res = append(res, service.Option{Value: op.Name})
			}
		}
	}

	jsonWrite(w, res)
}

// zone is a charges zone as edited by the UI
type zone struct {
	Price  float64 `json:"price"`
	Days   string  `json:"days"`
	Hours  string  `json:"hours"`
	Months string  `json:"months"`
}

func getZones(w http.ResponseWriter, req *http.Request) {
	op, err := Lookup(req.URL.Query().Get("operator"))
	if err != nil || op.Module3 == nil {
		http.Error(w, "unknown grid operator", http.StatusNotFound)
		return
	}

	data, _ := Load()

	res := struct {
		Year        int      `json:"year"`
		Preliminary bool     `json:"preliminary"`
		Periods     []Period `json:"periods"`
		Charges     float64  `json:"charges"`
		Zones       []zone   `json:"zones"`
	}{
		Year:        data.Year,
		Preliminary: op.Status == "vorlaeufig",
		Periods:     op.Periods(),
		Charges:     op.Charges(),
	}

	for _, s := range op.Zones() {
		res.Zones = append(res.Zones, zone{Price: s.Price, Hours: s.Hours, Months: s.Months})
	}

	jsonWrite(w, res)
}

func jsonWrite(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}
