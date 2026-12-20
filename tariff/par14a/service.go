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
			if len(op.Modules()) == 0 {
				continue
			}

			var modules []string
			for _, m := range op.Modules() {
				modules = append(modules, "Modul "+strconv.Itoa(m))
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

func jsonWrite(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}
