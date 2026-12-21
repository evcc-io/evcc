package datahub

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/spf13/cast"
)

const (
	keySoc      = "Powertrain.TractionBattery.StateOfCharge.Displayed"
	keyRange    = "Powertrain.TractionBattery.Range"
	keyStatus   = "Powertrain.TractionBattery.Charging.Status"
	keyLimitSoc = "Powertrain.TractionBattery.Charging.ChargeLimit"
)

// Provider implements the vehicle api from the streamed signals
type Provider struct {
	mu       sync.Mutex
	conn     *Connector
	signals  map[string]Signal
	received map[string]time.Time
}

// NewProvider creates a vehicle api provider subscribed to the vehicle's stream
func NewProvider(ctx context.Context, conn *Connector, vin string) *Provider {
	v := &Provider{
		conn:     conn,
		signals:  make(map[string]Signal),
		received: make(map[string]time.Time),
	}

	unsubscribe := conn.Subscribe(vin, v.update)

	go func() {
		<-ctx.Done()
		unsubscribe()
	}()

	return v
}

func (v *Provider) update(signals []Signal) {
	v.mu.Lock()
	defer v.mu.Unlock()

	now := time.Now()

	for _, s := range signals {
		key := s.Key()
		if key == "" {
			continue
		}

		// signals without vehicle time count as received now, so they keep the ordering intact
		if s.Timestamp.IsZero() {
			s.Timestamp.Time = now
		}

		// some signals are sent twice per reading with the same timestamp, metric value first (e.g. range in km, then miles).
		// The first value wins, older readings never overwrite newer ones.
		if cur, ok := v.signals[key]; ok && !s.Timestamp.After(cur.Timestamp.Time) {
			continue
		}

		v.signals[key] = s
		v.received[key] = now
	}
}

func (v *Provider) value(key string) (any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	s, ok := v.signals[key]
	if !ok || s.Value == nil || s.Value == "" {
		return nil, api.ErrNotAvailable
	}

	return s.Value, nil
}

func (v *Provider) String(key string) (string, error) {
	res, err := v.value(key)
	if err != nil {
		return "", err
	}

	return cast.ToStringE(res)
}

func (v *Provider) Float(key string) (float64, error) {
	res, err := v.value(key)
	if err != nil {
		return 0, err
	}

	f, err := cast.ToFloat64E(res)
	if err == nil && (math.IsNaN(f) || math.IsInf(f, 0)) {
		return 0, api.ErrNotAvailable
	}

	return f, err
}

var _ api.Battery = (*Provider)(nil)

// Soc implements the api.Vehicle interface
func (v *Provider) Soc() (float64, error) {
	res, err := v.Float(keySoc)
	if err == nil && (res < 0 || res > 100) {
		return 0, api.ErrNotAvailable
	}

	return res, err
}

var _ api.ChargeState = (*Provider)(nil)

// Status implements the api.ChargeState interface
func (v *Provider) Status() (api.ChargeStatus, error) {
	// the stream only sends changes, a missed one would keep the status forever
	v.mu.Lock()
	received := v.received[keyStatus]
	v.mu.Unlock()

	if v.conn != nil && !v.conn.Current(received) {
		return api.StatusNone, api.ErrNotAvailable
	}

	res, err := v.String(keyStatus)
	if err != nil {
		return api.StatusNone, err
	}

	switch strings.ToUpper(strings.NewReplacer("_", "", " ", "", "-", "").Replace(res)) {
	case "NOTCONNECTED":
		return api.StatusA, nil
	// INITIALIZATION: plugged in, the charger does not supply power yet
	case "INITIALIZATION", "PAUSED", "WAITINGTOCHARGE", "FULLYCHARGED":
		return api.StatusB, nil
	// BULKCHARGED: bulk phase finished, still charging at reduced power
	case "CHARGING", "BULKCHARGED":
		return api.StatusC, nil
	// FAULT does not tell the plug state, NOMESSAGE is sent after unplugging but not reliably.
	// Both leave the status to the charger.
	default:
		return api.StatusNone, fmt.Errorf("unknown charging status: %s", res)
	}
}

var _ api.VehicleRange = (*Provider)(nil)

// Range implements the api.VehicleRange interface
func (v *Provider) Range() (int64, error) {
	res, err := v.Float(keyRange)
	if err == nil && res < 0 {
		return 0, api.ErrNotAvailable
	}

	return int64(res), err
}

var _ api.SocLimiter = (*Provider)(nil)

// GetLimitSoc implements the api.SocLimiter interface
func (v *Provider) GetLimitSoc() (int64, error) {
	res, err := v.Float(keyLimitSoc)
	// 0 or -1 are sent when no limit is set
	if err == nil && (res <= 0 || res > 100) {
		return 0, api.ErrNotAvailable
	}

	return int64(res), err
}
