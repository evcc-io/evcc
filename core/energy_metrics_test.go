package core

import (
	"testing"
)

func isEqualFloat64(a, b *float64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func TestEnergyMetrics(t *testing.T) {
	f := func(f float64) *float64 { return &f }
	solar := func(f float64) EnergyShares { return EnergyShares{Pv: f, Autarky: f} }

	type tcStep = struct {
		kWh              float64
		shares           EnergyShares
		effPrice, effCo2 *float64
	}

	tc := []struct {
		title                         string
		steps                         []tcStep
		totalWh                       float64
		shares                        EnergyShares
		price, pricePerKWh, co2PerKWh *float64
	}{
		{
			"initial state",
			[]tcStep{},
			0, EnergyShares{}, nil, nil, nil,
		},
		{
			"energy value",
			[]tcStep{
				{0.1, EnergyShares{}, nil, nil},
				{0.2, EnergyShares{}, nil, nil},
			},
			200, EnergyShares{}, nil, nil, nil,
		},
		{
			"ignore lower energy value",
			[]tcStep{
				{0.2, EnergyShares{}, nil, nil},
				{0.1, EnergyShares{}, nil, nil},
			},
			200, EnergyShares{}, nil, nil, nil,
		},
		{
			"half solar",
			[]tcStep{
				{0.1, solar(1), nil, nil},
				{0.2, EnergyShares{}, nil, nil},
			},
			200, solar(0.5), nil, nil, nil,
		},
		{
			"only solar",
			[]tcStep{
				{0.1, solar(1), nil, nil},
				{0.2, solar(1), nil, nil},
			},
			200, solar(1), nil, nil, nil,
		},
		{
			"static price",
			[]tcStep{
				{1, EnergyShares{}, f(0.5), nil},
			},
			1000, EnergyShares{}, f(0.5), f(0.5), nil,
		},
		{
			"dynamic price",
			[]tcStep{
				{1, EnergyShares{}, f(1), nil},
				{2, EnergyShares{}, f(0), nil},
			},
			2000, EnergyShares{}, f(1), f(0.5), nil,
		},
		{
			"dynamic price",
			[]tcStep{
				{2, EnergyShares{}, f(1), nil},
				{4, EnergyShares{}, f(0), nil},
			},
			4000, EnergyShares{}, f(2), f(0.5), nil,
		},
		{
			"static co2",
			[]tcStep{
				{1, EnergyShares{}, nil, f(500)},
			},
			1000, EnergyShares{}, nil, nil, f(500),
		},
		{
			"dynamic co2",
			[]tcStep{
				{1, EnergyShares{}, nil, f(1000)},
				{2, EnergyShares{}, nil, f(0)},
			},
			2000, EnergyShares{}, nil, nil, f(500),
		},
		{
			"grid only, half, full solar, half, grid only",
			[]tcStep{
				{1, EnergyShares{}, f(2), f(200)},
				{2, solar(0.5), f(1), f(50)},
				{3, solar(1), f(0), f(0)},
				{4, solar(0.5), f(1), f(50)},
				{5, EnergyShares{}, f(2), f(200)},
			},
			5000, solar(0.4), f(6), f(1.2), f(100),
		},
		{
			"solar, solar battery, grid battery, grid",
			[]tcStep{
				{1, EnergyShares{Pv: 1, Autarky: 1}, nil, nil},
				{2, EnergyShares{Battery: 1, Autarky: 1}, nil, nil},
				{3, EnergyShares{Battery: 1}, nil, nil},
				{4, EnergyShares{}, nil, nil},
			},
			4000, EnergyShares{Pv: 0.25, Battery: 0.5, Autarky: 0.5}, nil, nil, nil,
		},
	}

	for _, tc := range tc {
		var s EnergyMetrics

		for _, tc := range tc.steps {
			s.SetEnvironment(tc.shares, tc.effPrice, tc.effCo2)
			s.Update(tc.kWh)
		}

		if s.TotalWh() != tc.totalWh {
			t.Errorf("%s: TotalWh was incorrect, got: %.3f, want: %.3f.", tc.title, s.TotalWh(), tc.totalWh)
		}
		if shares := (EnergyShares{Pv: s.PvShare(), Battery: s.BatteryShare(), Autarky: s.Autarky()}); shares != tc.shares {
			t.Errorf("%s: shares were incorrect, got: %+v, want: %+v.", tc.title, shares, tc.shares)
		}
		price := s.Price()
		if !isEqualFloat64(price, tc.price) {
			t.Errorf("%s: Price was incorrect, got: %v, want: %v.", tc.title, *price, *tc.price)
		}
		pricePerKWh := s.PricePerKWh()
		if !isEqualFloat64(pricePerKWh, tc.pricePerKWh) {
			t.Errorf("%s: PricePerKWh was incorrect, got: %v, want: %v.", tc.title, *pricePerKWh, *tc.pricePerKWh)
		}
		co2PerKWh := s.Co2PerKWh()
		if !isEqualFloat64(co2PerKWh, tc.co2PerKWh) {
			t.Errorf("%s: Co2PerKWh was incorrect, got: %v, want: %v.", tc.title, *co2PerKWh, *tc.co2PerKWh)
		}
	}

	// reset
	var s EnergyMetrics
	s.SetEnvironment(EnergyShares{Pv: 0.5, Battery: 0.5, Autarky: 1}, f(1), f(1))
	s.Update(1)
	s.Reset()
	if s.TotalWh() != 0 || s.Autarky() != 0 || s.PvShare() != 0 || s.BatteryShare() != 0 || s.Co2PerKWh() != nil || s.Price() != nil || s.PricePerKWh() != nil {
		t.Errorf("Metrics not properly reset %+v", s)
	}
}
