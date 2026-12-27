package core

import (
	"errors"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/core/wrapper"
	"github.com/evcc-io/evcc/tariff"
	"github.com/jinzhu/now"
)

func (lp *Loadpoint) chargeMeterTotal() float64 {
	m, ok := api.Cap[api.MeterEnergy](lp.chargeMeter)
	if !ok {
		return 0
	}

	f, err := m.TotalEnergy()
	if err != nil {
		if !errors.Is(err, api.ErrNotAvailable) {
			lp.log.ERROR.Printf("charge total import: %v", err)
		}
		return 0
	}

	lp.log.DEBUG.Printf("charge total import: %.3fkWh", f)

	return f
}

// createSession creates a charging session. The created timestamp is empty until set by evChargeStartHandler.
// The session is not persisted yet. That will only happen when stopSession is called.
func (lp *Loadpoint) createSession() {
	// test guard
	if lp.db == nil || lp.session != nil {
		return
	}

	meterStart := lp.chargeMeterTotal()
	lp.session = lp.db.New(meterStart)

	if v := lp.GetVehicle(); v != nil {
		lp.session.Vehicle = v.GetTitle()
	} else if lp.chargerHasFeature(api.IntegratedDevice) {
		lp.session.Vehicle = lp.GetTitle()
	}

	if c, ok := api.Cap[api.Identifier](lp.charger); ok {
		if ids, err := c.Identify(); err == nil {
			if idx := slices.IndexFunc(ids, func(id string) bool { return id != "" }); idx >= 0 {
				lp.session.Identifier = ids[idx]
			}
		}
	}

	if lp.site != nil {
		lp.session.ReferencePricePerKWh = tariff.AverageRate(lp.site.GetTariff(api.TariffUsageGrid), 24*time.Hour)
		lp.session.ReferenceCo2PerKWh = tariff.AverageRate(lp.site.GetTariff(api.TariffUsageCo2), 24*time.Hour)
	}

	// energy
	lp.energyMetrics.Reset()
	if _, estimator := lp.getVehicleAndSocEstimator(); estimator != nil {
		estimator.Reset()
	}
	lp.energyMetrics.Publish("session", lp)
	lp.publish(keys.ChargedEnergy, lp.GetChargedEnergy())
}

// applyEnergyMetrics writes current energy metrics into the session and persists it.
func (lp *Loadpoint) applyEnergyMetrics(s *session.Session) {
	if meterStop := lp.chargeMeterTotal(); meterStop > 0 {
		s.MeterStop = &meterStop
	}

	if soc := lp.vehicleSoc; soc > 0 && !lp.chargerHasFeature(api.Heating) {
		s.SocEnd = &soc
	}

	// added range by linear projection from current range and soc delta
	if rng := float64(lp.vehicleRange); rng > 0 && s.SocStart != nil && s.SocEnd != nil && *s.SocEnd > *s.SocStart {
		added := rng * (*s.SocEnd - *s.SocStart) / *s.SocEnd
		s.AddedRange = &added
	}

	s.SolarPercentage = new(lp.energyMetrics.SolarPercentage())
	s.Price = lp.energyMetrics.Price()
	s.PricePerKWh = lp.energyMetrics.PricePerKWh()
	s.Co2PerKWh = lp.energyMetrics.Co2PerKWh()
	s.ChargedEnergy = lp.energyMetrics.TotalWh() / 1e3
}

const (
	// sessionPersistInterval bounds session DB writes while charging; the session is always persisted on stop
	sessionPersistInterval      = time.Minute
	sessionEnergyErrLogInterval = 5 * time.Minute
)

// stopSession ends a charging session segment and persists the session.
func (lp *Loadpoint) stopSession() {
	s := lp.session

	// test guard
	if lp.db == nil || s == nil {
		return
	}

	// abort the session if charging has never started
	if s.Created.IsZero() {
		return
	}

	s.Finished = lp.clock.Now()
	s.ChargeDuration = new(lp.chargeDuration.Abs())

	lp.applyEnergyMetrics(s)
	lp.db.Persist(s)
}

// reportSessionStop ends the OCPP transaction of the session. A charging pause is not
// the end of a session, so this runs once the session is cleared, not per segment.
func (lp *Loadpoint) reportSessionStop(s *session.Session) {
	if r := lp.reporter(); r != nil {
		r.SessionStop(lp.id, lp.sessionRegisterKWh(s)*1e3)
	}
}

type sessionOption func(*session.Session)

// updateSession updates any parameter of a charging session and persists the session.
func (lp *Loadpoint) updateSession(opts ...sessionOption) {
	// test guard
	if lp.db == nil || lp.session == nil {
		return
	}

	for _, opt := range opts {
		opt(lp.session)
	}

	if !lp.session.Created.IsZero() {
		lp.db.Persist(lp.session)
	}
}

// clearSession clears the charging session without persisting it.
func (lp *Loadpoint) clearSession() {
	// test guard
	if lp.db == nil {
		return
	}

	if s := lp.session; s != nil && !s.Created.IsZero() {
		lp.reportSessionStop(s)
	}

	lp.session = nil
}

// finalizeSessionEnergy re-reads charged energy and persists/reports it. force
// bypasses the report-rule and persist-interval gates for the disconnect/stop
// paths, where the final value must not be dropped; the per-tick call that
// feeds an active OCPP report rule passes false, so loadpoints without one
// skip the extra meter read entirely.
func (lp *Loadpoint) finalizeSessionEnergy(force bool) {
	s := lp.session
	if lp.db == nil || s == nil || s.Created.IsZero() {
		return
	}

	// a value dropping at disconnect must not count as transaction start
	if lp.energyCounter.beforeTxn {
		return
	}

	// chargers like go-e keep the last session's energy while disconnected,
	// see publishChargeProgress; force bypasses this since the disconnect
	// path calls here specifically to capture the final value
	if !force && !lp.connected() {
		return
	}

	r := lp.reporter()
	if !force && (r == nil || !r.Enabled(lp.id)) {
		return
	}

	f, err := lp.chargeRater.ChargedEnergy()
	if err != nil {
		if lp.clock.Since(lp.sessionEnergyErrLogged) >= sessionEnergyErrLogInterval {
			lp.log.ERROR.Printf("session energy: %v", err)
			lp.sessionEnergyErrLogged = lp.clock.Now()
		}
		return
	}

	chargedKWh := lp.energyCounter.value(f)
	if chargedKWh > maxSessionEnergy {
		lp.log.WARN.Printf("ignoring implausible session energy: %.3fkWh", chargedKWh)
		return
	}
	if chargedKWh <= s.ChargedEnergy {
		return
	}

	lp.log.DEBUG.Printf("session energy: %.3f -> %.3fkWh", s.ChargedEnergy, chargedKWh)

	lp.energyMetrics.Update(chargedKWh)

	lp.applyEnergyMetrics(s)

	if force || lp.clock.Since(lp.sessionPersisted) >= sessionPersistInterval {
		lp.db.Persist(s)
		lp.sessionPersisted = lp.clock.Now()
	}

	if r != nil {
		r.SessionMeter(lp.id, lp.sessionRegisterKWh(s)*1e3)
	}
}

func (lp *Loadpoint) resetHeatingSession() {
	if lp.session == nil || !lp.chargerHasFeature(api.Heating) || !lp.chargerHasFeature(api.IntegratedDevice) {
		return
	}

	if !now.With(lp.clock.Now()).BeginningOfDay().After(lp.session.Created) {
		return
	}

	lp.stopSession()
	lp.clearSession()

	if cr, ok := lp.chargeRater.(wrapper.ChargeResetter); ok {
		cr.ResetCharge()
	}
	if ct, ok := lp.chargeTimer.(wrapper.ChargeResetter); ok {
		ct.ResetCharge()
	}

	// a charger keeps counting its own values across the daily session change
	lp.energyCounter.rebase(lp.readChargedEnergy)
	lp.durationCounter.rebase(lp.readChargeDuration)

	lp.createSession()
}
