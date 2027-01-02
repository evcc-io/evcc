package core

import (
	"os"
	"testing"

	"github.com/evcc-io/evcc/util/sponsor"
)

// TestMain sponsors the package once before any test starts, so goroutines leaked by
// fire-and-forget optimizer triggers never race with a test writing sponsor.Subject
func TestMain(m *testing.M) {
	sponsor.Subject = "test"
	planMarginShare = 0 // expect exact plan durations and energies, see withPlanMargin
	os.Exit(m.Run())
}

// defaultPlanMarginShare is initialized before TestMain zeroes the share
var defaultPlanMarginShare = planMarginShare

// withPlanMargin enables the plan margin for a single test
func withPlanMargin(t *testing.T) {
	planMarginShare = defaultPlanMarginShare
	t.Cleanup(func() { planMarginShare = 0 })
}
