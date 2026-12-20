package par14a

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/evcc-io/evcc/server/service"
)

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /operators", getOperators)
	mux.HandleFunc("GET /modules", getModules)
	mux.HandleFunc("GET /zones", getZones)

	service.Register("par14a", mux)
}

var status = map[string]string{"vorlaeufig": "vorläufig", "endgueltig": "endgültig"}

// ct formats a price in ct/kWh the German way
func ct(f float64) string {
	return strings.ReplaceAll(strconv.FormatFloat(f, 'f', -1, 64), ".", ",")
}

func getOperators(w http.ResponseWriter, req *http.Request) {
	res := []service.Option{}

	if data, err := Load(); err == nil {
		for _, op := range data.Operators {
			var modules []string
			for _, m := range op.Modules() {
				modules = append(modules, "Modul "+strconv.Itoa(m))
			}
			if len(modules) == 0 {
				continue
			}

			res = append(res, service.Option{
				Value: op.Name,
				Label: strings.Join(modules, ", "),
				Hint:  fmt.Sprintf("%d, %s", data.Year, status[op.Status]),
			})
		}
	}

	jsonWrite(w, res)
}

func getModules(w http.ResponseWriter, req *http.Request) {
	res := []service.Option{}

	if op, err := Lookup(req.URL.Query().Get("operator")); err == nil {
		if op.Module2 != nil {
			res = append(res, service.Option{
				Value: "2",
				Label: "Modul 2",
				Hint:  ct(*op.Module2) + " ct/kWh",
			})
		}
		if m3 := op.Module3; m3 != nil {
			res = append(res, service.Option{
				Value: "3",
				Label: "Modul 3",
				Hint:  fmt.Sprintf("HT %s, ST %s, NT %s ct/kWh", ct(m3.HT), ct(m3.ST), ct(m3.NT)),
			})
		}
	}

	jsonWrite(w, res)
}

// zone is a charges zone as edited by the UI, the comment names its origin
type zone struct {
	Price   float64 `json:"price"`
	Days    string  `json:"days"`
	Hours   string  `json:"hours"`
	Months  string  `json:"months"`
	Comment string  `json:"comment"`
}

func getZones(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()

	op, err := Lookup(q.Get("operator"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	module, _ := strconv.Atoi(q.Get("module"))
	charges, _ := strconv.ParseFloat(q.Get("charges"), 64)

	specs, err := op.Zones(module, charges)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	res := make([]zone, len(specs))
	for i, s := range specs {
		res[i] = zone{
			Price:   s.Price,
			Hours:   s.Hours,
			Months:  s.Months,
			Comment: fmt.Sprintf("§14a %s, Modul %d", op.Name, module),
		}
	}

	jsonWrite(w, res)
}

func jsonWrite(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}
