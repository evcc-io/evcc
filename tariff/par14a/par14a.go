// Package par14a provides the German §14a EnWG grid fees per grid operator from the Par14a-Database,
// https://github.com/the78mole/Par14a-Database, data licensed CC BY 4.0.
package par14a

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/evcc-io/evcc/tariff/fixed"
)

//go:generate go run ./generate -year 2027

//go:embed par14a.json
var raw []byte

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

func (q Quarter) active() bool {
	return q.HT != "" || q.NT != ""
}

// Load returns the embedded data
var Load = sync.OnceValues(func() (Data, error) {
	var res Data
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, err
	}
	return res, res.Validate()
})

// Validate checks names are unique and all zones parse
func (d Data) Validate() error {
	names := make(map[string]bool, len(d.Operators))
	for _, op := range d.Operators {
		if names[op.Name] {
			return fmt.Errorf("duplicate operator: %s", op.Name)
		}
		names[op.Name] = true

		for _, m := range op.Modules() {
			zones, err := op.Zones(m, 0)
			if err == nil {
				_, err = fixed.ParseZones(zones)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", op.Name, err)
			}
		}
	}
	return nil
}

// Lookup finds an operator by name
func Lookup(name string) (Operator, error) {
	data, err := Load()
	if err != nil {
		return Operator{}, err
	}

	for _, op := range data.Operators {
		if op.Name == name {
			return op, nil
		}
	}

	return Operator{}, fmt.Errorf("unknown grid operator: %s", name)
}

// Modules returns the modules that change the energy price
func (op Operator) Modules() []int {
	var res []int
	if op.Module2 != nil {
		res = append(res, 2)
	}
	if op.Module3 != nil {
		res = append(res, 3)
	}
	return res
}

// charge applies the difference to the standard energy price in ct/kWh to charges in currency/kWh
func (op Operator) charge(charges, price float64) float64 {
	return math.Round((charges+(price-op.Standard)/100)*1e6) / 1e6
}

var quarterMonths = [4]string{"jan,feb,mar", "apr,may,jun", "jul,aug,sep", "oct,nov,dec"}

// Zones returns charges zones for the module, assuming charges include the standard grid fee
func (op Operator) Zones(module int, charges float64) ([]fixed.ZoneSpec, error) {
	switch module {
	case 2:
		if op.Module2 == nil {
			return nil, errors.New("module 2 not available")
		}
		return []fixed.ZoneSpec{{Price: op.charge(charges, *op.Module2)}}, nil

	case 3:
		m3 := op.Module3
		if m3 == nil {
			return nil, errors.New("module 3 not available")
		}

		var res []fixed.ZoneSpec
		for i, q := range m3.Quarters {
			if !q.active() {
				continue
			}

			// later zones win, so a deviating ST covers the whole day before NT and HT
			if m3.ST != op.Standard {
				res = append(res, fixed.ZoneSpec{Price: op.charge(charges, m3.ST), Months: quarterMonths[i]})
			}

			// one zone per time range, as the UI edits them
			for _, tier := range []struct {
				price float64
				hours string
			}{{m3.NT, q.NT}, {m3.HT, q.HT}} {
				if tier.hours == "" {
					continue
				}
				for hours := range strings.SplitSeq(tier.hours, ",") {
					res = append(res, fixed.ZoneSpec{Price: op.charge(charges, tier.price), Hours: hours, Months: quarterMonths[i]})
				}
			}
		}
		return res, nil

	default:
		return nil, fmt.Errorf("invalid module: %d", module)
	}
}
