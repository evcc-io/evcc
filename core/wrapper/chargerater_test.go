package wrapper

import (
	"errors"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestNoMeter(t *testing.T) {
	cr := NewChargeRater(util.NewLogger("foo"), nil)
	clck := clock.NewMock()
	cr.clck = clck

	cr.StartCharge(false)
	clck.Add(time.Hour)

	if f, err := cr.ChargedEnergy(); f != 0 || err != nil {
		t.Errorf("energy: %.1f %v", f, err)
	}

	cr.StartCharge(true)

	// 1kWh
	clck.Add(time.Hour)
	cr.SetChargePower(1e3)
	cr.SetChargePower(1e3) // should be ignored as time is identical

	// 0kWh
	clck.Add(time.Hour)
	cr.SetChargePower(0)

	cr.StopCharge()

	// 1kWh - not counted
	clck.Add(time.Hour)
	cr.SetChargePower(1e3)

	if f, err := cr.ChargedEnergy(); f != 1 || err != nil {
		t.Errorf("energy: %.1f %v", f, err)
	}

	// continue
	cr.StartCharge(true)

	// 1kWh
	clck.Add(2 * time.Hour)
	cr.SetChargePower(1e3)
	cr.StopCharge()

	if f, err := cr.ChargedEnergy(); f != 3 || err != nil {
		t.Errorf("energy: %.1f %v", f, err)
	}
}

func TestWrappedMeter(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mm := api.NewMockMeter(ctrl)
	me := api.NewMockMeterEnergy(ctrl)

	type EnergyDecorator struct {
		api.Meter
		api.MeterEnergy
	}

	cm := &EnergyDecorator{Meter: mm, MeterEnergy: me}

	cr := NewChargeRater(util.NewLogger("foo"), cm)
	clck := clock.NewMock()
	cr.clck = clck

	me.EXPECT().TotalEnergy().Return(2.0, nil)

	cr.StartCharge(false)

	// ignored with meter present
	clck.Add(time.Hour)
	cr.SetChargePower(1e3)
	clck.Add(time.Hour)
	cr.SetChargePower(0)

	me.EXPECT().TotalEnergy().Return(3.0, nil)

	cr.StopCharge()

	me.EXPECT().TotalEnergy().Return(3.0, nil)
	if f, err := cr.ChargedEnergy(); f != 1 || err != nil {
		t.Errorf("energy: %.1f %v", f, err)
	}

	// ignored with meter present
	clck.Add(time.Hour)
	cr.SetChargePower(1e3)

	// continue
	me.EXPECT().TotalEnergy().Return(10.0, nil)

	cr.StartCharge(true)
	clck.Add(time.Hour) // actual timing ignored as energy comes from meter

	me.EXPECT().TotalEnergy().Return(12.0, nil)

	cr.StopCharge()

	me.EXPECT().TotalEnergy().Return(12.0, nil)
	if f, err := cr.ChargedEnergy(); f != 3 || err != nil {
		t.Errorf("energy: %.1f %v", f, err)
	}
}

// TestDeferredBaseline covers the OCPP transaction-recovery case: the meter is
// not yet readable when StartCharge fires, so the baseline must be latched on
// the first successful TotalEnergy() read instead of defaulting to zero
// (which would cause the lifetime register to be reported as session energy).
func TestDeferredBaseline(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mm := api.NewMockMeter(ctrl)
	me := api.NewMockMeterEnergy(ctrl)

	type EnergyDecorator struct {
		api.Meter
		api.MeterEnergy
	}

	cm := &EnergyDecorator{Meter: mm, MeterEnergy: me}

	cr := NewChargeRater(util.NewLogger("foo"), cm)
	clck := clock.NewMock()
	cr.clck = clck

	// meter not yet available at StartCharge — recovered transaction before first MeterValues
	me.EXPECT().TotalEnergy().Return(0.0, errors.New("not available"))

	cr.StartCharge(true)

	// first read also fails — must surface the error, not a bogus delta
	me.EXPECT().TotalEnergy().Return(0.0, errors.New("not available"))

	if _, err := cr.ChargedEnergy(); err == nil {
		t.Errorf("expected error while meter unavailable")
	}

	// first successful read latches the baseline (lifetime register, e.g. 939 kWh)
	me.EXPECT().TotalEnergy().Return(939.080, nil)

	if f, err := cr.ChargedEnergy(); f != 0 || err != nil {
		t.Errorf("expected 0 on baseline-latch read, got %.3f %v", f, err)
	}

	// subsequent reads return delta against the latched baseline
	me.EXPECT().TotalEnergy().Return(942.080, nil)

	if f, err := cr.ChargedEnergy(); f != 3 || err != nil {
		t.Errorf("expected 3kWh delta, got %.3f %v", f, err)
	}

	me.EXPECT().TotalEnergy().Return(944.080, nil)

	cr.StopCharge()

	me.EXPECT().TotalEnergy().Return(944.080, nil)
	if f, err := cr.ChargedEnergy(); f != 5 || err != nil {
		t.Errorf("final energy: %.1f %v", f, err)
	}
}

func TestTailEnergy(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mm := api.NewMockMeter(ctrl)
	me := api.NewMockMeterEnergy(ctrl)

	type EnergyDecorator struct {
		api.Meter
		api.MeterEnergy
	}

	cr := NewChargeRater(util.NewLogger("foo"), &EnergyDecorator{Meter: mm, MeterEnergy: me})
	clck := clock.NewMock()
	cr.clck = clck

	me.EXPECT().TotalEnergy().Return(100.0, nil).Times(2)
	cr.StartCharge(false)
	cr.StartCharge(true)

	me.EXPECT().TotalEnergy().Return(110.0, nil)
	cr.StopCharge()

	// meter keeps counting while the charger ramps down, session gets the full meter delta
	me.EXPECT().TotalEnergy().Return(110.05, nil)
	cr.StartCharge(true)

	me.EXPECT().TotalEnergy().Return(120.0, nil)
	cr.StopCharge()

	me.EXPECT().TotalEnergy().Return(120.0, nil)
	if f, err := cr.ChargedEnergy(); f < 19.999 || f > 20.001 || err != nil {
		t.Errorf("energy: %.3f %v", f, err)
	}

	// final reading within the tail window
	clck.Add(30 * time.Second)
	me.EXPECT().TotalEnergy().Return(120.07, nil)
	_, _ = cr.ChargedEnergy()

	// repeated reading is not counted twice
	me.EXPECT().TotalEnergy().Return(120.07, nil)
	_, _ = cr.ChargedEnergy()

	// standby consumption after the tail window is ignored and the meter no longer read
	clck.Add(maxTailDuration + time.Second)
	me.EXPECT().TotalEnergy().Return(120.5, nil)
	if f, err := cr.ChargedEnergy(); f < 20.069 || f > 20.071 || err != nil {
		t.Errorf("energy: %.3f %v", f, err)
	}

	if f, err := cr.ChargedEnergy(); f < 20.069 || f > 20.071 || err != nil {
		t.Errorf("energy: %.3f %v", f, err)
	}

	// new session discards the stop reading
	me.EXPECT().TotalEnergy().Return(150.0, nil)
	cr.StartCharge(false)

	if f, err := cr.ChargedEnergy(); f != 0 || err != nil {
		t.Errorf("energy: %.3f %v", f, err)
	}
}

func TestTailEnergyDeferredBaseline(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mm := api.NewMockMeter(ctrl)
	me := api.NewMockMeterEnergy(ctrl)

	type EnergyDecorator struct {
		api.Meter
		api.MeterEnergy
	}

	cr := NewChargeRater(util.NewLogger("foo"), &EnergyDecorator{Meter: mm, MeterEnergy: me})
	clck := clock.NewMock()
	cr.clck = clck

	me.EXPECT().TotalEnergy().Return(100.0, nil).Times(2)
	cr.StartCharge(false)
	cr.StartCharge(true)

	me.EXPECT().TotalEnergy().Return(110.0, nil)
	cr.StopCharge()

	// meter not readable when charging resumes
	me.EXPECT().TotalEnergy().Return(0.0, errors.New("not available"))
	cr.StartCharge(true)

	// tail is added when the baseline is latched
	me.EXPECT().TotalEnergy().Return(110.05, nil)
	if f, err := cr.ChargedEnergy(); f < 10.049 || f > 10.051 || err != nil {
		t.Errorf("energy: %.3f %v", f, err)
	}

	me.EXPECT().TotalEnergy().Return(120.0, nil)
	cr.StopCharge()

	me.EXPECT().TotalEnergy().Return(120.0, nil)
	if f, err := cr.ChargedEnergy(); f < 19.999 || f > 20.001 || err != nil {
		t.Errorf("energy: %.3f %v", f, err)
	}
}

func TestEnableEnergy(t *testing.T) {
	ctrl := gomock.NewController(t)

	mm := api.NewMockMeter(ctrl)
	me := api.NewMockMeterEnergy(ctrl)

	type EnergyDecorator struct {
		api.Meter
		api.MeterEnergy
	}

	cr := NewChargeRater(util.NewLogger("foo"), &EnergyDecorator{Meter: mm, MeterEnergy: me})
	clck := clock.NewMock()
	cr.clck = clck

	energy := func(expected float64) {
		t.Helper()
		f, err := cr.ChargedEnergy()
		require.NoError(t, err)
		assert.InDelta(t, expected, f, 1e-6)
	}

	stop := func(f float64) {
		// ChargedEnergy reads the meter again for tail energy
		me.EXPECT().TotalEnergy().Return(f, nil).Times(2)
		cr.StopCharge()
	}

	me.EXPECT().TotalEnergy().Return(100.0, nil)
	cr.StartCharge(false)

	// charging starts before the status update detects it
	me.EXPECT().TotalEnergy().Return(100.1, nil)
	cr.EnableCharge()

	clck.Add(2 * time.Minute)
	me.EXPECT().TotalEnergy().Return(100.4, nil)
	cr.StartCharge(true)

	stop(101.0)
	energy(0.9)

	// enable within tail window adds the tail energy
	clck.Add(30 * time.Second)
	me.EXPECT().TotalEnergy().Return(101.2, nil)
	cr.EnableCharge()

	me.EXPECT().TotalEnergy().Return(101.3, nil)
	cr.StartCharge(true)

	stop(101.5)
	energy(1.4)

	// later start without enable uses its own reading, standby is excluded
	clck.Add(maxTailDuration + time.Second)
	me.EXPECT().TotalEnergy().Return(102.0, nil)
	cr.StartCharge(true)

	stop(102.5)
	energy(1.9)

	// enable long before charging starts is ignored
	clck.Add(maxTailDuration + time.Second)
	me.EXPECT().TotalEnergy().Return(103.0, nil)
	cr.EnableCharge()

	clck.Add(maxStartDelay + time.Second)
	me.EXPECT().TotalEnergy().Return(103.5, nil)
	cr.StartCharge(true)

	stop(104.0)
	energy(2.4)

	// reset drops the energy since enable
	clck.Add(maxTailDuration + time.Second)
	me.EXPECT().TotalEnergy().Return(104.5, nil)
	cr.EnableCharge()

	me.EXPECT().TotalEnergy().Return(104.8, nil)
	cr.ResetCharge()

	me.EXPECT().TotalEnergy().Return(105.0, nil)
	cr.StartCharge(true)

	stop(105.2)
	energy(0.4)

	// plug-in and charging detected in the same status update keep the enable reading
	clck.Add(maxTailDuration + time.Second)
	me.EXPECT().TotalEnergy().Return(106.0, nil)
	cr.EnableCharge()

	me.EXPECT().TotalEnergy().Return(106.1, nil)
	cr.StartCharge(false)

	me.EXPECT().TotalEnergy().Return(106.2, nil)
	cr.StartCharge(true)

	stop(106.5)
	energy(0.5)
}
