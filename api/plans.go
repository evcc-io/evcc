package api

import (
	"encoding/json"
	"time"
)

type RepeatingPlan struct {
	Weekdays []int  `json:"weekdays"` // 0-6 (Sunday-Saturday)
	Time     string `json:"time"`     // HH:MM
	Soc      int    `json:"soc"`      // target soc
	Active   bool   `json:"active"`   // active flag
}

type PlanStrategy struct {
	Co2          bool          `json:"co2"`          // optimize by emissions instead of the default planner tariff
	Continuous   bool          `json:"continuous"`   // force continuous planning
	Precondition time.Duration `json:"precondition"` // precondition duration in seconds
}

type planStrategy struct {
	Co2          bool  `json:"co2"`
	Continuous   bool  `json:"continuous"`   // force continuous planning
	Precondition int64 `json:"precondition"` // precondition duration in seconds
}

func (ps PlanStrategy) MarshalJSON() ([]byte, error) {
	return json.Marshal(planStrategy{
		Co2:          ps.Co2,
		Continuous:   ps.Continuous,
		Precondition: int64(ps.Precondition.Seconds()),
	})
}

func (ps *PlanStrategy) UnmarshalJSON(data []byte) error {
	var res planStrategy
	if err := json.Unmarshal(data, &res); err != nil {
		return err
	}

	*ps = PlanStrategy{
		Co2:          res.Co2,
		Continuous:   res.Continuous,
		Precondition: time.Duration(res.Precondition) * time.Second,
	}

	return nil
}

// UnmarshalMapstructure decodes the JSON format, where precondition is in seconds
func (ps *PlanStrategy) UnmarshalMapstructure(input any) error {
	b, err := json.Marshal(input)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, ps)
}
