package meter

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/rct"
	"golang.org/x/sync/errgroup"
)

// RCT implements the api.Meter interface
type RCT struct {
	implement.Caps
	conn          *rct.Connection // connection with the RCT device
	usage         string          // grid, pv, battery
	externalPower bool            // whether to query external power

	mu           sync.Mutex
	rSocStrategy *uint8 // remembers overwritten soc strategy value
}

// takeRSocStrategy atomically returns and clears the saved soc strategy, or nil
// if none is saved (e.g. BatteryNormal applied twice in a row, #31471).
func (m *RCT) takeRSocStrategy() *uint8 {
	m.mu.Lock()
	defer m.mu.Unlock()

	s := m.rSocStrategy
	m.rSocStrategy = nil
	return s
}

// setRSocStrategyIfAbsent saves strategy unless a value is already saved.
// External is never saved since it is evcc's own override (#35719).
func (m *RCT) setRSocStrategyIfAbsent(strategy uint8) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.rSocStrategy == nil && strategy != rct.SOCTargetExternal {
		m.rSocStrategy = &strategy
	}
}

// hasRSocStrategy reports whether a soc strategy is currently saved
func (m *RCT) hasRSocStrategy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rSocStrategy != nil
}

// socStrategyToRestore returns the soc strategy to write on BatteryNormal, or nil.
// Without a saved value only External is reset to Internal, keeping user choices (#35719).
func (m *RCT) socStrategyToRestore(current func() (uint8, error)) (*uint8, error) {
	if s := m.takeRSocStrategy(); s != nil {
		return s, nil
	}

	s, err := current()
	if err != nil || s != rct.SOCTargetExternal {
		return nil, err
	}

	internal := rct.SOCTargetInternal
	return &internal, nil
}

var (
	rctMu    sync.Mutex
	rctCache = make(map[string]*rct.Connection)
)

func init() {
	registry.AddCtx("rct", NewRCTFromConfig)
}

// NewRCTFromConfig creates an RCT from generic config
func NewRCTFromConfig(ctx context.Context, other map[string]any) (api.Meter, error) {
	cc := struct {
		batterySocLimits   `mapstructure:",squash"`
		batteryPowerLimits `mapstructure:",squash"`
		pvMaxACPower       `mapstructure:",squash"`
		Uri, Usage         string
		Capacity           float64
		Capacity2          float64
		ExternalPower      bool
		Cache              time.Duration
	}{
		batterySocLimits: batterySocLimits{
			MinSoc: 20,
			MaxSoc: 95,
		},
		batteryPowerLimits: batteryPowerLimits{
			MaxChargePower:    10000,
			MaxDischargePower: 10000,
		},
		Cache: 30 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.Usage == "" {
		return nil, errors.New("missing usage")
	}

	return NewRCT(ctx, cc.Uri, cc.Usage, cc.batterySocLimits, cc.batteryPowerLimits, cc.Cache, cc.ExternalPower, cc.Capacity, cc.Capacity2, cc.pvMaxACPower.Decorator())
}

// NewRCT creates an RCT meter
func NewRCT(ctx context.Context, uri, usage string, batterySocLimits batterySocLimits, batteryPowerLimits batteryPowerLimits, cache time.Duration, externalPower bool, capacity, capacity2 float64, maxACPower func() float64) (api.Meter, error) {
	log := util.NewLogger("rct")

	// re-use connections
	rctMu.Lock()
	conn, ok := rctCache[uri]
	if !ok {
		var err error
		conn, err = rct.NewConnection(ctx, uri, rct.WithErrorCallback(func(err error) {
			if err != nil {
				log.ERROR.Println(err)
			}
		}), rct.WithLogger(log.TRACE.Printf), rct.WithTimeout(cache))
		if err != nil {
			rctMu.Unlock()
			return nil, err
		}

		rctCache[uri] = conn
	}
	rctMu.Unlock()

	m := &RCT{
		Caps:          implement.New(),
		usage:         strings.ToLower(usage),
		conn:          conn,
		externalPower: externalPower,
	}

	implement.Has(m, implement.MeterEnergy(m.totalEnergy))

	if usage != "pv" {
		implement.Has(m, implement.MeterReturnEnergy(m.returnEnergy))
	}

	if usage == "pv" {
		curtail := func(percent int) error {
			return m.conn.Write(rct.BufVControlPowerReduction, floatVal(float64(percent)/100))
		}

		curtailed := func() (int, error) {
			r, err := m.queryFloat(rct.BufVControlPowerReduction)
			// round, the float32 round-trip does not reproduce the written percent exactly
			return int(math.Round(r * 100)), err
		}

		implement.Has(m, implement.Curtailer(curtailed, curtail))
		implement.May(m, implement.MaxACPowerGetter(maxACPower))
	}

	if usage == "battery" {
		// validate capacity configuration for dual battery setups
		if capacity2 > 0 && capacity == 0 {
			return nil, errors.New("missing first battery capacity")
		}

		batterySoc := func() (float64, error) {
			soc, err := m.queryFloat(rct.BatterySoC)
			if err != nil {
				return 0, err
			}

			if capacity2 == 0 {
				return soc * 100, err
			}

			soc2, err := m.queryFloat(rct.BatteryPlaceholder0Soc)
			return (soc*capacity + soc2*capacity2) / (capacity + capacity2) * 100, err
		}

		implement.Has(m, implement.Battery(batterySoc))
		implement.May(m, implement.BatterySocLimiter(batterySocLimits.Decorator()))
		implement.May(m, implement.BatteryPowerLimiter(batteryPowerLimits.Decorator()))

		if capacity != 0 {
			implement.Has(m, implement.BatteryCapacity(func() (float64, error) { return capacity + capacity2, nil }))
		}

		batteryMode := func(mode api.BatteryMode) error {
			if mode != api.BatteryNormal {
				batStatus, err := m.queryInt32(rct.BatteryStatus2)
				if err != nil {
					return err
				}

				// check for normal operating mode
				if batStatus != 0 && batStatus != 1032 && batStatus != 2048 {
					return fmt.Errorf("invalid battery operating mode: %d", batStatus)
				}

				// read soc strategy to reset afterwards
				if !m.hasRSocStrategy() {
					strategy, err := m.queryUint8(rct.PowerMngSocStrategy)
					if err != nil {
						return err
					}
					m.setRSocStrategyIfAbsent(strategy)
				}
			}

			var writes []func() error

			switch mode {
			case api.BatteryNormal:
				strategy, err := m.socStrategyToRestore(func() (uint8, error) {
					return m.queryUint8(rct.PowerMngSocStrategy)
				})
				if err != nil {
					return err
				}

				if strategy != nil {
					writes = append(writes, func() error {
						return m.writeSocStrategy(*strategy)
					})
				}

				writes = append(writes, func() error {
					return m.conn.Write(rct.BatterySoCTargetMin, floatVal(batterySocLimits.MinSoc/100))
				})

				writes = append(writes, func() error {
					return m.conn.Write(rct.PowerMngSocMax, floatVal(batterySocLimits.MaxSoc/100))
				})

				writes = append(writes, func() error {
					return m.conn.Write(rct.PowerMngBatteryPowerExternW, floatVal(0))
				})

			case api.BatteryHoldDischarge:
				writes = append(writes, func() error {
					return m.conn.Write(rct.PowerMngSocMax, floatVal(batterySocLimits.MaxSoc/100))
				})

				writes = append(writes, func() error {
					// hold at current SoC (not MaxSoc): otherwise the gap between current
					// and target SoC lets the inverter charge from the grid (#31280)
					soc, err := m.queryFloat(rct.BatterySoC)
					if err != nil {
						return err
					}
					return m.conn.Write(rct.BatterySoCTargetMin, floatVal(soc))
				})

				// strategy last so the hold targets are already in place
				writes = append(writes, func() error {
					return m.writeSocStrategy(rct.SOCTargetInternal)
				})

			case api.BatteryCharge:
				writes = append(writes, func() error {
					return m.conn.Write(rct.PowerMngUseGridPowerEnable, []byte{1})
				})

				writes = append(writes, func() error {
					return m.conn.Write(rct.PowerMngBatteryPowerExternW, floatVal(-batteryPowerLimits.MaxChargePower))
				})

				writes = append(writes, func() error {
					// can't go lower than 5%
					return m.conn.Write(rct.BatterySoCTargetMin, floatVal(0.05))
				})

				writes = append(writes, func() error {
					return m.writeSocStrategy(rct.SOCTargetExternal)
				})

			case api.BatteryHoldCharge:
				writes = append(writes, func() error {
					return m.conn.Write(rct.BatterySoCTargetMin, floatVal(batterySocLimits.MinSoc/100))
				})

				writes = append(writes, func() error {
					return m.conn.Write(rct.PowerMngSocMax, floatVal(batterySocLimits.MinSoc/100))
				})

				// strategy last so the hold targets are already in place
				writes = append(writes, func() error {
					return m.writeSocStrategy(rct.SOCTargetInternal)
				})

			case api.BatteryDischarge:
				writes = append(writes, func() error {
					return m.conn.Write(rct.PowerMngBatteryPowerExternW, floatVal(batteryPowerLimits.MaxDischargePower))
				})

				writes = append(writes, func() error {
					return m.conn.Write(rct.BatterySoCTargetMin, floatVal(batterySocLimits.MinSoc/100))
				})

				writes = append(writes, func() error {
					return m.writeSocStrategy(rct.SOCTargetExternal)
				})

			default:
				return errInvalidBatteryMode(mode)
			}

			// write sequentially, the inverter drops concurrent writes (#36498)
			// attempt all writes so one failure does not leave the rest unapplied
			var errs []error
			for _, write := range writes {
				errs = append(errs, write())
			}

			return errors.Join(errs...)
		}

		implement.Has(m, implement.BatteryController(m.getBatteryModes, batteryMode))
	}

	return m, nil
}

// getBatteryModes are the modes the batteryMode setter implements
func (m *RCT) getBatteryModes() []api.BatteryMode {
	return []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge, api.BatteryDischarge}
}

// CurrentPower implements the api.Meter interface
func (m *RCT) CurrentPower() (float64, error) {
	switch m.usage {
	case "grid":
		return m.queryFloat(rct.TotalGridPowerW)

	case "pv":
		var eg errgroup.Group
		var a, b, c float64

		eg.Go(func() error {
			var err error
			a, err = m.queryFloat(rct.SolarGenAPowerW)
			return err
		})

		eg.Go(func() error {
			var err error
			b, err = m.queryFloat(rct.SolarGenBPowerW)
			return err
		})

		if m.externalPower {
			eg.Go(func() error {
				var err error
				c, err = m.queryFloat(rct.S0ExternalPowerW)
				return err
			})
		}

		err := eg.Wait()
		return a + b + c, err

	case "battery":
		return m.queryFloat(rct.BatteryPowerW)

	default:
		return 0, fmt.Errorf("invalid usage: %s", m.usage)
	}
}

// totalEnergy implements the api.MeterEnergy interface
func (m *RCT) totalEnergy() (float64, error) {
	switch m.usage {
	case "grid":
		res, err := m.queryFloat(rct.TotalEnergyGridLoadWh)
		return res / 1000, err

	case "pv":
		var eg errgroup.Group
		var a, b, c float64

		eg.Go(func() error {
			var err error
			a, err = m.queryFloat(rct.TotalEnergySolarGenAWh)
			return err
		})

		eg.Go(func() error {
			var err error
			b, err = m.queryFloat(rct.TotalEnergySolarGenBWh)
			return err
		})

		if m.externalPower {
			eg.Go(func() error {
				var err error
				c, err = m.queryFloat(rct.TotalExternalEnergyWh)
				return err
			})
		}

		err := eg.Wait()
		return (a + b + c) / 1000, err

	case "battery":
		res, err := m.queryFloat(rct.TotalEnergyBattOutWh)
		return res / 1000, err

	default:
		return 0, fmt.Errorf("invalid usage: %s", m.usage)
	}
}

// returnEnergy implements the api.MeterReturnEnergy interface
func (m *RCT) returnEnergy() (float64, error) {
	switch m.usage {
	case "grid":
		res, err := m.queryFloat(rct.TotalEnergyGridFeedInWh)
		return -res / 1000, err

	case "battery":
		res, err := m.queryFloat(rct.TotalEnergyBattInWh)
		return res / 1000, err

	default:
		return 0, fmt.Errorf("invalid usage: %s", m.usage)
	}
}

func floatVal(f float64) []byte {
	data := make([]byte, 4)
	binary.BigEndian.PutUint32(data, math.Float32bits(float32(f)))
	return data
}

// writeSocStrategy writes the soc strategy and reads it back, the inverter drops writes while waking from standby (#36498)
func (m *RCT) writeSocStrategy(strategy uint8) error {
	return writeVerified(strategy, func(v uint8) error {
		return m.conn.Write(rct.PowerMngSocStrategy, []byte{v})
	}, func() (uint8, error) {
		return m.queryUint8Uncached(rct.PowerMngSocStrategy)
	})
}

// writeVerified writes the value until reading it back confirms it was applied
func writeVerified(val uint8, write func(uint8) error, read func() (uint8, error)) error {
	var err error
	for range 3 {
		if err = write(val); err != nil {
			return err
		}

		var res uint8
		if res, err = read(); err == nil && res == val {
			return nil
		}
		if err == nil {
			err = fmt.Errorf("write not applied: got %d, want %d", res, val)
		}
	}

	return err
}

// queryUint8Uncached reads the value from the device, ignoring values cached before the call
func (m *RCT) queryUint8Uncached(id rct.Identifier) (uint8, error) {
	start := time.Now()

	return queryRCT(id, func(id rct.Identifier) (uint8, error) {
		if dg, ts := m.conn.Get(id); dg != nil && ts.After(start) {
			return dg.Uint8()
		}

		if _, err := m.conn.Send(&rct.Datagram{Cmd: rct.Read, Id: id}); err != nil {
			return 0, err
		}

		return 0, rct.ErrMustRetry
	})
}

func queryRCT[T any](id rct.Identifier, fun func(id rct.Identifier) (T, error)) (T, error) {
	bo := backoff.NewExponentialBackOff(
		backoff.WithInitialInterval(500*time.Millisecond),
		backoff.WithMaxInterval(2*time.Second),
		backoff.WithMaxElapsedTime(10*time.Second))

	return backoff.RetryWithData(func() (T, error) {
		return fun(id)
	}, bo)
}

// queryFloat adds retry logic of recoverable errors to QueryFloat32
func (m *RCT) queryFloat(id rct.Identifier) (float64, error) {
	res, err := queryRCT(id, m.conn.QueryFloat32)
	return float64(res), err
}

// queryInt32 adds retry logic of recoverable errors to QueryInt32
func (m *RCT) queryInt32(id rct.Identifier) (int32, error) {
	return queryRCT(id, m.conn.QueryInt32)
}

// queryUint8 adds retry logic of recoverable errors to QueryUint8
func (m *RCT) queryUint8(id rct.Identifier) (uint8, error) {
	return queryRCT(id, m.conn.QueryUint8)
}
