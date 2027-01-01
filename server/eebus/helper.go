package eebus

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	eebusapi "github.com/evcc-io/eebus-go/api"
	ucapi "github.com/evcc-io/eebus-go/usecases/api"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	spineapi "github.com/evcc-io/spine-go/api"
	"github.com/evcc-io/spine-go/model"
)

// PhaseValues returns the values of the phases present, in phase order
func PhaseValues(m map[model.ElectricalConnectionPhaseNameType]float64) []float64 {
	var res []float64
	for _, phase := range ucapi.PhaseNameMapping {
		if v, ok := m[phase]; ok {
			res = append(res, v)
		}
	}
	return res
}

func WrapError(err error) error {
	if errors.Is(err, eebusapi.ErrDataNotAvailable) || errors.Is(err, eebusapi.ErrDataInvalid) {
		return api.ErrNotAvailable
	}
	return err
}

// WriteTimeout bounds how long an awaited eebus write waits for its result.
const WriteTimeout = 10 * time.Second

// Await runs a control write and waits for the remote device's result, returning
// an error if the write is rejected or no result arrives within WriteTimeout.
func Await(write func(func(model.ResultDataType, model.MsgCounterType)) (*model.MsgCounterType, error)) error {
	res := make(chan model.ResultDataType, 1)

	if _, err := write(func(r model.ResultDataType, _ model.MsgCounterType) { res <- r }); err != nil {
		return err
	}

	select {
	case r := <-res:
		if r.ErrorNumber != nil && *r.ErrorNumber != 0 {
			err := fmt.Errorf("write rejected: %d", *r.ErrorNumber)
			if r.Description != nil {
				err = fmt.Errorf("%w (%s)", err, *r.Description)
			}
			return err
		}
		return nil
	case <-time.After(WriteTimeout):
		return errors.New("write result timeout")
	}
}

// limitTimeout keeps the retries inside the 60s the spec grants the Energy Guard.
const limitTimeout = 50 * time.Second

// AssertLimit states the current limit to a newly available Controllable System
// ([LPC-913]/[LPP-913]). Blocks while retrying- the CS ignores writes that do not
// follow a heartbeat and may reject them while still in state "init". Retrying
// stops when ctx is cancelled, i.e. when the device is gone.
func AssertLimit(ctx context.Context, log *util.Logger, write func() error) {
	bo := backoff.NewExponentialBackOff(backoff.WithMaxElapsedTime(limitTimeout))
	if err := backoff.Retry(write, backoff.WithContext(bo, ctx)); err != nil && ctx.Err() == nil {
		log.DEBUG.Printf("assert limit: %v", err)
	}
}

// WriteFailsafeConsumptionLimit sets the limit the Controllable System falls back to when it
// loses the Energy Guard heartbeat. A zero or invalid power keeps the device default.
func WriteFailsafeConsumptionLimit(ctx context.Context, log *util.Logger, uc ucapi.EgLPCInterface, entity spineapi.EntityRemoteInterface, power float64) {
	if !(power > 0) || math.IsInf(power, 0) || entity == nil || !uc.IsScenarioAvailableAtEntity(entity, LPCFailsafe) {
		return
	}

	bo := backoff.NewExponentialBackOff(backoff.WithMaxElapsedTime(limitTimeout))
	if err := backoff.Retry(func() error {
		_, err := uc.WriteFailsafeConsumptionActivePowerLimit(entity, power, nil)
		return err
	}, backoff.WithContext(bo, ctx)); err != nil && ctx.Err() == nil {
		log.WARN.Printf("failsafe consumption limit: %v", err)
	}
}

// EntityRemoved reports a use case support update that removes entity, and drops the cached
// reference: it is stale once a connected device re-adds its entities (#36631).
func EntityRemoved(uc eebusapi.UseCaseInterface, mu sync.Locker, cached *spineapi.EntityRemoteInterface, entity spineapi.EntityRemoteInterface) bool {
	if slices.ContainsFunc(uc.RemoteEntitiesScenarios(), func(s eebusapi.RemoteEntityScenarios) bool {
		return s.Entity == entity
	}) {
		return false
	}

	mu.Lock()
	defer mu.Unlock()

	if *cached == entity {
		*cached = nil
	}

	return true
}

func LogEntities(log *log.Logger, actor string, uc eebusapi.UseCaseInterface) {
	ss := uc.RemoteEntitiesScenarios()
	if len(ss) > 0 {
		log.Printf("%s:", actor)
	}

	for _, s := range ss {
		var desc string
		if d := s.Entity.Description(); d != nil {
			desc = string(*d)
		}

		log.Printf("  entity: %s scenarios: %v meta: %s (%s)", s.Entity.Address(), s.Scenarios, s.Entity.EntityType(), desc)
	}
}
