package vehicle

import (
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/soc"
)

var _ API = (*dummy)(nil)

type dummy struct {
	api.Vehicle
}

func (v *dummy) Instance() api.Vehicle {
	return v.Vehicle
}

func (v *dummy) Name() string {
	return ""
}

// GetMode returns the charge mode
func (v *dummy) GetMode() api.ChargeMode {
	return ""
}

// SetMode sets the charge mode
func (v *dummy) SetMode(mode api.ChargeMode) {
}

// GetAlwaysCharge returns the always charge state
func (v *dummy) GetAlwaysCharge() api.AlwaysCharge {
	return ""
}

// SetAlwaysCharge sets the always charge state
func (v *dummy) SetAlwaysCharge(ac api.AlwaysCharge) {
}

// GetMinSoc returns the min soc
func (v *dummy) GetMinSoc() int {
	return 0
}

// SetMinSoc sets the min soc
func (v *dummy) SetMinSoc(soc int) {
}

// GetLimitSoc returns the limit soc
func (v *dummy) GetLimitSoc() int {
	return 0
}

// SetLimitSoc sets the limit soc
func (v *dummy) SetLimitSoc(soc int) {
}

// GetPlanSoc returns the charge plan soc
func (v *dummy) GetPlanSoc() (time.Time, int) {
	return time.Time{}, 0
}

// SetPlanSoc sets the charge plan soc
func (v *dummy) SetPlanSoc(ts time.Time, soc int) error {
	return nil
}

// SetRepeatingPlans stores every repeating plan
func (v *dummy) SetRepeatingPlans(plans []api.RepeatingPlan) error {
	return nil
}

func (v *dummy) GetRepeatingPlans() []api.RepeatingPlan {
	return nil
}

func (v *dummy) GetPlanStrategy() api.PlanStrategy {
	return api.PlanStrategy{}
}

func (v *dummy) SetPlanStrategy(strategy api.PlanStrategy) error {
	return nil
}

// GetPausedUntil returns the pause repeating plans until timestamp
func (v *dummy) GetPausedUntil() time.Time {
	return time.Time{}
}

// SetPausedUntil sets the pause repeating plans until timestamp
func (v *dummy) SetPausedUntil(ts time.Time) error {
	return nil
}

func (v *dummy) ChargeGradient() soc.GradientStore {
	return noStore{}
}

// noStore keeps nothing for vehicles without settings
type noStore struct{}

func (noStore) Get() soc.Gradient { return soc.Gradient{} }

func (noStore) Set(soc.Gradient) error { return nil }
