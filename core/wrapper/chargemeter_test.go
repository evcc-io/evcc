package wrapper

import (
	"testing"
)

func TestProxyChargeMeter(t *testing.T) {
	tc := []float64{600, 1000, 2000}
	m := ChargeMeter{}

	for _, f := range tc {
		m.SetPower(f)

		if p, err := m.CurrentPower(); p != f || err != nil {
			t.Errorf("power: %.1f %v", p, err)
		}
	}
}
