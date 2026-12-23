// Package par14a provides the German §14a EnWG grid fees per grid operator from the Par14a-Database,
// https://github.com/the78mole/Par14a-Database, data licensed CC BY 4.0.
package par14a

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/evcc-io/evcc/tariff/fixed"
)

// Not part of go generate: upstream rebuilds its releases, so the result is not reproducible.
// Update with go run ./generate -year 2027

//go:embed par14a_*.json
var files embed.FS

// Data is a converted Par14a-Database release
type Data struct {
	Version   string     `json:"version"`
	Year      int        `json:"year"`
	License   string     `json:"license"`
	Operators []Operator `json:"operators"`
}

// Operator holds the net energy prices of one grid operator in ct/kWh
type Operator struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Standard float64  `json:"standard"`
	Module2  *float64 `json:"module2,omitempty"`
	Module3  *Module3 `json:"module3,omitempty"`
}

// Module3 holds the time-variable grid fee, quarters without windows are inactive
type Module3 struct {
	HT       float64    `json:"ht"`
	ST       float64    `json:"st"`
	NT       float64    `json:"nt"`
	Quarters [4]Quarter `json:"quarters"`
}

// Quarter holds HT and NT hours in fixed zone syntax, the remaining time is ST
type Quarter struct {
	HT string `json:"ht,omitempty"`
	NT string `json:"nt,omitempty"`
}

// load returns the embedded data in ascending order of years
var load = sync.OnceValues(func() ([]Data, error) {
	// sorted by filename
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil, err
	}

	var res []Data
	for _, e := range entries {
		raw, err := files.ReadFile(e.Name())
		if err != nil {
			return nil, err
		}

		var data Data
		if err := json.Unmarshal(raw, &data); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if err := data.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}

		res = append(res, data)
	}

	return res, nil
})

// Validate checks names are unique and all zones parse
func (d Data) Validate() error {
	names := make(map[string]bool, len(d.Operators))
	for _, op := range d.Operators {
		if names[op.Name] {
			return fmt.Errorf("duplicate operator: %s", op.Name)
		}
		names[op.Name] = true

		if _, err := fixed.ParseZones(op.zones()); err != nil {
			return fmt.Errorf("%s: %w", op.Name, err)
		}
	}
	return nil
}

// Sheet is the module 3 price sheet of a grid operator for one year
type Sheet struct {
	Operator
	Year  int
	Zones fixed.Zones // prices deviating from Charges, later zones win
}

// Sheets are the price sheets of one grid operator in ascending order of years
type Sheets []Sheet

// ForYear returns the sheet for the given year. Without one the closest earlier sheet applies,
// or the first if there is none.
func (s Sheets) ForYear(year int) Sheet {
	var res Sheet
	for i, sheet := range s {
		if i == 0 || sheet.Year <= year {
			res = sheet
		}
	}
	return res
}

// Lookup returns the price sheets of the operator with given id
func Lookup(id string) (Sheets, error) {
	years, err := load()
	if err != nil {
		return nil, err
	}

	var res Sheets
	for _, data := range years {
		for _, op := range data.Operators {
			if op.ID != id || op.Module3 == nil {
				continue
			}

			zones, err := fixed.ParseZones(op.zones())
			if err != nil {
				return nil, err
			}
			res = append(res, Sheet{Operator: op, Year: data.Year, Zones: zones})
		}
	}

	if len(res) == 0 {
		return nil, fmt.Errorf("unknown grid operator: %s", id)
	}

	return res, nil
}

// eur converts a price in ct/kWh to EUR/kWh
func eur(ct float64) float64 {
	return math.Round(ct*1e4) / 1e6
}

// Tier is one price level of a period, without hours it applies to the remaining time
type Tier struct {
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Hours string  `json:"hours,omitempty"`
}

// Period groups the months sharing the same time windows
type Period struct {
	Months string `json:"months"`
	Tiers  []Tier `json:"tiers"`

	quarter Quarter
}

const allDay = "00:00-00:00"

var quarterMonths = [4]string{"jan,feb,mar", "apr,may,jun", "jul,aug,sep", "oct,nov,dec"}

// display joins the ranges before and after midnight, e.g. 23:00-06:00
func display(hours string) string {
	ranges := strings.Split(hours, ",")
	start := slices.IndexFunc(ranges, func(r string) bool { return strings.HasSuffix(r, "-00:00") })
	end := slices.IndexFunc(ranges, func(r string) bool { return strings.HasPrefix(r, "00:00-") })
	if start < 0 || end < 0 || start == end {
		return hours
	}

	night := strings.TrimSuffix(ranges[start], "00:00") + strings.TrimPrefix(ranges[end], "00:00-")
	ranges[start] = night
	return strings.Join(slices.Delete(ranges, end, end+1), ",")
}

// Periods returns the net module 3 prices in EUR/kWh for the whole year
func (op Operator) Periods() []Period {
	m3 := op.Module3
	if m3 == nil {
		return nil
	}

	var res []Period
	for i, q := range m3.Quarters {
		if idx := slices.IndexFunc(res, func(p Period) bool { return p.quarter == q }); idx >= 0 {
			res[idx].Months += "," + quarterMonths[i]
			continue
		}

		p := Period{Months: quarterMonths[i], quarter: q}
		if q.HT != "" {
			p.Tiers = append(p.Tiers, Tier{Name: "peak", Price: eur(m3.HT), Hours: display(q.HT)})
		}

		switch {
		case q == Quarter{}:
			p.Tiers = append(p.Tiers, Tier{Name: "standard", Price: eur(op.Standard)})
		case q.NT == allDay:
			p.Tiers = append(p.Tiers, Tier{Name: "offpeak", Price: eur(m3.NT)})
		default:
			if q.NT != "" {
				p.Tiers = append(p.Tiers, Tier{Name: "offpeak", Price: eur(m3.NT), Hours: display(q.NT)})
			}
			p.Tiers = append(p.Tiers, Tier{Name: "standard", Price: eur(m3.ST)})
		}

		res = append(res, p)
	}

	return res
}

// Charges returns the net standard grid fee in EUR/kWh
func (op Operator) Charges() float64 {
	return eur(op.Standard)
}

// zones returns the module 3 prices deviating from Charges as charges zones, later zones win
func (op Operator) zones() []fixed.ZoneSpec {
	var res []fixed.ZoneSpec
	for _, p := range op.Periods() {
		for _, tier := range slices.Backward(p.Tiers) {
			if tier.Hours == "" {
				if tier.Price != op.Charges() {
					res = append(res, fixed.ZoneSpec{Price: tier.Price, Months: p.Months})
				}
				continue
			}

			hours := p.quarter.NT
			if tier.Name == "peak" {
				hours = p.quarter.HT
			}
			res = append(res, fixed.ZoneSpec{Price: tier.Price, Hours: hours, Months: p.Months})
		}
	}

	return res
}
