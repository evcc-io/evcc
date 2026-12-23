package par14a

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/evcc-io/evcc/server/service"
)

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /operators", getOperators)
	mux.HandleFunc("GET /fees", getFees)

	service.Register("par14a", mux)
}

// getOperators lists all operators offering module 3 in any year
func getOperators(w http.ResponseWriter, req *http.Request) {
	years, err := load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	res := []service.Option{}
	seen := make(map[string]bool)

	// latest name wins
	for _, data := range slices.Backward(years) {
		for _, op := range data.Operators {
			if op.Module3 != nil && !seen[op.ID] {
				seen[op.ID] = true
				res = append(res, service.Option{Value: op.ID, Label: op.Name})
			}
		}
	}

	slices.SortStableFunc(res, func(a, b service.Option) int {
		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})

	jsonWrite(w, res)
}

// getFees returns the fees applied today
func getFees(w http.ResponseWriter, req *http.Request) {
	sheets, err := Lookup(req.URL.Query().Get("operator"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	sheet := sheets.ForYear(time.Now().Year())

	jsonWrite(w, struct {
		Year        int      `json:"year"`
		Preliminary bool     `json:"preliminary"`
		Periods     []Period `json:"periods"`
	}{
		Year:        sheet.Year,
		Preliminary: sheet.Status == "vorlaeufig",
		Periods:     sheet.Periods(),
	})
}

func jsonWrite(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}
