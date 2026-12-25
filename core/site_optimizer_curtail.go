package core

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/config"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/samber/lo"
)

// exportCurtailRestore holds the percent to restore per device curtailed by the optimizer,
// persisted to release the devices after a restart
const exportCurtailRestore settings.Value[map[string]int] = "optimizerCurtailRestore"

// storeExportRestore writes to the database right away to survive a crash
func storeExportRestore(restore map[string]int) error {
	if err := exportCurtailRestore.Set(restore); err != nil {
		return err
	}
	return settings.Persist()
}

// exportLimiters returns the curtailment devices that leave self-consumption alone
func (site *Site) exportLimiters() []curtailable {
	return lo.Filter(site.curtailables(), func(m curtailable, _ int) bool {
		return hasFeature(m.Curtailer, api.ExportLimit)
	})
}

// optimizerCurtailsExport reports whether the optimizer may curtail export
func (site *Site) optimizerCurtailsExport() bool {
	return site.Automatic() && len(site.exportLimiters()) > 0
}

// exportCurtailedSolar returns the solar energy left per slot without export: home demand is still served
func exportCurtailedSolar(ft, gt []float32) []float32 {
	return lo.Map(ft, func(v float32, i int) float32 { return min(v, gt[i]) })
}

// planCurtailsExport reports whether the plan curtails in the slot and exports nothing.
// Curtailing next to export is excess above the export limit, which zero export would waste.
func planCurtailsExport(res optimizer.OptimizationResult, slot int, slotHours float64) bool {
	if slot < 0 || slotHours <= 0 || slot >= len(res.SolarCurtailed) || slot >= len(res.GridExport) {
		return false
	}

	return float64(res.SolarCurtailed[slot])/slotHours > suggestionThreshold &&
		float64(res.GridExport[slot])/slotHours <= suggestionThreshold
}

// setExportCurtailed remembers the plan's decision until the end of its slot
func (site *Site) setExportCurtailed(curtail bool, until time.Time) {
	site.Lock()
	defer site.Unlock()

	site.optimizer.curtailUntil = time.Time{}
	if curtail {
		site.optimizer.curtailUntil = until
	}
}

// curtailExport stops export while the plan curtails and restores the previous limit afterwards
func (site *Site) curtailExport(now time.Time) error {
	// a running solve is about to decide on the slot, reapplySuggestions skips it as well
	solving := !site.optimizer.mu.TryLock()

	site.RLock()
	until := site.optimizer.curtailUntil
	site.RUnlock()

	if !solving {
		site.optimizerUnlock()
	}

	// drop entries of removed devices, a new one may reuse the name
	stored := exportCurtailRestore.Get()
	restore := lo.PickBy(stored, func(key string, _ int) bool {
		return slices.ContainsFunc(site.curtailers, func(dev config.Device[api.Curtailer]) bool {
			return dev.Config().Name == key
		})
	})

	if len(restore) < len(stored) {
		if err := storeExportRestore(restore); err != nil {
			return err
		}
	}

	if site.optimizerCurtailsExport() {
		if now.Before(until) {
			return site.stopExport(restore, until)
		}
		if solving && !until.IsZero() {
			return nil
		}
	}
	return site.restoreExport(restore)
}

func (site *Site) stopExport(restore map[string]int, until time.Time) error {
	var errs error

	for _, m := range site.exportLimiters() {
		// written again in every slot, a device may have reset its limit meanwhile
		if site.exportStopped[m.key].Equal(until) {
			continue
		}

		// a stored percent is older than a failed write or a restart, the device may already read zero
		if _, ok := restore[m.key]; !ok {
			// single attempt, the next cycle retries without blocking the control loop
			percent, err := m.CurtailedPercent()
			if errors.Is(err, api.ErrNotAvailable) {
				// no limit to restore afterwards: leave the device alone
				continue
			}
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("%s curtailed: %w", m.name, err))
				continue
			}

			restore[m.key] = percent

			// stored before writing, a crash in between must not leave the device curtailed
			if err := storeExportRestore(restore); err != nil {
				errs = errors.Join(errs, err)
				continue
			}
		}

		if err := m.SetCurtailPercent(0); err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s curtail: %w", m.name, err))
			continue
		}

		if site.exportStopped == nil {
			site.exportStopped = make(map[string]time.Time)
		}
		site.exportStopped[m.key] = until
		site.log.DEBUG.Printf("%s curtail: optimizer stops export", m.name)
	}

	return errs
}

func (site *Site) restoreExport(restore map[string]int) error {
	if len(restore) == 0 {
		return nil
	}

	var hemsPercent *int
	if site.hems != nil {
		hemsPercent = site.hems.CurtailedPercent()
	}

	var errs error

	for _, m := range site.curtailables() {
		percent, ok := restore[m.key]
		if !ok {
			continue
		}
		if hemsPercent != nil {
			percent = *hemsPercent
		}

		if err := m.SetCurtailPercent(percent); err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s curtail: %w", m.name, err))
			continue
		}

		site.log.DEBUG.Printf("%s curtail: optimizer restores %d%%", m.name, percent)
		delete(restore, m.key)
		delete(site.exportStopped, m.key)
		errs = errors.Join(errs, storeExportRestore(restore))
	}

	return errs
}
