package charger

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAnkerSolixV1InvalidCurrent(t *testing.T) {
	wb := new(AnkerSolixV1)

	for _, current := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 5.9, 6553.6} {
		assert.Error(t, wb.MaxCurrentMillis(current), current)
	}
}
