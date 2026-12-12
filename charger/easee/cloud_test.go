package easee

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsTNGrid(t *testing.T) {
	assert.True(t, isTNGrid(PowerGridTN3Phase))
	assert.True(t, isTNGrid(PowerGridTN2PhasePin234))
	assert.True(t, isTNGrid(PowerGridTN1Phase))

	assert.False(t, isTNGrid(4))  // IT3Phase
	assert.False(t, isTNGrid(5))  // IT1Phase
	assert.False(t, isTNGrid(0))  // absent / unknown
	assert.False(t, isTNGrid(99)) // arbitrary unknown
}
