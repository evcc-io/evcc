package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	sunspec "github.com/andig/gosunspec"
	"github.com/andig/gosunspec/layout"
	"github.com/andig/gosunspec/typelabel"
	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	gridx "github.com/grid-x/modbus"
	"github.com/volkszaehler/mbmd/meters"
	sunsdev "github.com/volkszaehler/mbmd/meters/sunspec"
)

// ModbusSunspec implements modbus RTU and TCP access
type ModbusSunspec struct {
	log     *util.Logger
	conn    *modbus.Connection
	device  *sunspecDevice
	op      modbus.SunSpecOperation
	alt     []modbus.SunSpecOperation // read if op is not implemented, never written
	scale   float64
	mask    uint64
	nan     bool
	nonzero bool
}

func init() {
	registry.AddCtx("sunspec", NewModbusSunspecFromConfig)
}

// NewModbusSunspecFromConfig creates Modbus plugin
func NewModbusSunspecFromConfig(ctx context.Context, other map[string]any) (Plugin, error) {
	cc := struct {
		modbus.Settings `mapstructure:",squash"`
		Value           []string
		Scale           float64
		BitMask         string
		Nan             bool // report the not-implemented sentinel as 0, like the modbus *nan encodings
		NonZero         bool // treat 0 as not implemented, for points where 0 is no valid value
		ConnectDelay    time.Duration
	}{
		Scale: 1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	var mask uint64
	if cc.BitMask != "" {
		var err error
		if mask, err = modbus.DecodeMask(cc.BitMask); err != nil {
			return nil, err
		}
	}

	modbus.Lock()
	defer modbus.Unlock()

	conn, err := cc.Settings.Connection(ctx)
	if err != nil {
		return nil, err
	}

	// set non-default connect delay
	conn.ConnectDelay(cc.ConnectDelay)

	log := util.NewLogger("sunspec")
	conn.Logger(log.TRACE)

	if len(cc.Value) == 0 {
		return nil, errors.New("value is required")
	}

	devices, partial := sunspecDevices.Get(conn)
	if devices == nil {
		// the device tree captures the client gosunspec uses for all further
		// block reads and writes, hence wrap it in the deduplicating cache
		devices, err = sunspecDeviceTree(newSunspecCachedClient(conn), modbus.Backoff())
		if err != nil && !errors.Is(err, meters.ErrPartiallyOpened) {
			return nil, err
		}

		partial = err != nil
		sunspecDevices.Put(conn, devices, partial)
	}

	device := sunspecSubDevices.Get(conn, cc.SubDevice)
	if device == nil {
		// silence KOSTAL implementation errors
		device = &sunspecDevice{SunSpec: sunsdev.NewDevice("sunspec", cc.SubDevice)}
		if err := device.InitializeWithTree(devices); err != nil {
			return nil, err
		}

		sunspecSubDevices.Put(conn, cc.SubDevice, device)
	}

	var ops []modbus.SunSpecOperation
	for _, val := range cc.Value {
		op, err := modbus.ParsePoint(val)
		if err != nil {
			return nil, fmt.Errorf("invalid sunspec value: %s", cc.Value)
		}
		ops = append(ops, op)
	}

	mb := &ModbusSunspec{
		log:     log,
		conn:    conn,
		device:  device,
		scale:   cc.Scale,
		mask:    mask,
		nan:     cc.Nan,
		nonzero: cc.NonZero,
	}

	device.mu.Lock()
	defer device.mu.Unlock()

	var (
		found   []modbus.SunSpecOperation
		readErr error
	)
	for _, op := range ops {
		block, _, err := device.QueryPointAny(conn, op.Model, op.Block, op.Point)
		if err == nil {
			found = append(found, op)
		} else if block != nil && !errors.Is(err, sunspec.ErrNoSuchPoint) {
			// the block exists but could not be read
			readErr = fmt.Errorf("model %d block %d point %s: %w", op.Model, op.Block, op.Point, err)
		}
	}

	if len(found) == 0 {
		if readErr != nil {
			return nil, readErr
		}

		err := fmt.Errorf("sunspec model not found: %v: %w", ops, ErrNoValue)

		// none of the models present, callers may treat this as an unsupported feature.
		// A partial tree may lack models the device has, hence keep failing.
		if !partial && !hasSunspecModel(devices[cc.SubDevice], ops) {
			err = fmt.Errorf("%w: %w", err, api.ErrNotAvailable)
		}

		return nil, err
	}

	mb.op, mb.alt = found[0], found[1:]

	return mb, nil
}

// hasSunspecModel checks if the device provides any of the operations' models
func hasSunspecModel(device sunspec.Device, ops []modbus.SunSpecOperation) bool {
	ids := make([]sunspec.ModelId, 0, len(ops))
	for _, op := range ops {
		ids = append(ids, sunspec.ModelId(op.Model))
	}

	return len(device.Collect(sunspec.OneOfSeveralModelIds(ids))) > 0
}

// recoverToError converts a panic into *err, for sunspec point access that panics on type mismatch.
func recoverToError(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("panic: %v", r)
	}
}

func (m *ModbusSunspec) floatGetter() (f float64, err error) {
	defer recoverToError(&err)

	m.device.mu.Lock()
	defer m.device.mu.Unlock()

	res, err := m.queryPoint(m.op)
	for _, op := range m.alt {
		if !errors.Is(err, meters.ErrNaN) {
			break
		}
		res, err = m.queryPoint(op)
	}

	if err != nil {
		// not implemented sentinel: report missing so energy totals are not rebased,
		// unless the template opted into zero (e.g. an unused mppt string)
		if errors.Is(err, meters.ErrNaN) {
			if m.nan {
				return 0, nil
			}
			return 0, api.ErrNotAvailable
		}
		return 0, err
	}

	return m.scale * res, nil
}

// queryPoint reads a single point. The device lock must be held by the caller.
func (m *ModbusSunspec) queryPoint(op modbus.SunSpecOperation) (float64, error) {
	res, err := m.device.QueryPoint(m.conn, op.Model, op.Block, op.Point)
	if err != nil {
		return 0, fmt.Errorf("model %d block %d point %s: %w", op.Model, op.Block, op.Point, err)
	}

	m.log.TRACE.Printf("model %d block %d point %s: %v", op.Model, op.Block, op.Point, res)

	if m.nonzero && res == 0 {
		return 0, fmt.Errorf("model %d block %d point %s: %w", op.Model, op.Block, op.Point, meters.ErrNaN)
	}

	return res, nil
}

var _ FloatGetter = (*Modbus)(nil)

// FloatGetter executes configured modbus read operation and implements func() (float64, error)
func (m *ModbusSunspec) FloatGetter() (func() (f float64, err error), error) {
	return m.floatGetter, nil
}

var _ IntGetter = (*Modbus)(nil)

// IntGetter executes configured modbus read operation and implements IntProvider
func (m *ModbusSunspec) IntGetter() (func() (int64, error), error) {
	g, err := m.FloatGetter()

	return func() (int64, error) {
		res, err := g()
		return int64(math.Round(res)), err
	}, err
}

var _ BoolGetter = (*ModbusSunspec)(nil)

// BoolGetter treats any non-zero raw value as true, ANDing an optional bitmask in first.
// Reads the point directly since FloatGetter's ScaledValue panics on enum/bitfield points.
func (m *ModbusSunspec) BoolGetter() (func() (bool, error), error) {
	return func() (res bool, err error) {
		defer recoverToError(&err)

		m.device.mu.Lock()
		defer m.device.mu.Unlock()

		_, point, err := m.blockPoint()
		if err != nil {
			return false, err
		}

		val, err := pointInt64(point)
		if err != nil {
			return false, fmt.Errorf("model %d block %d point %s: %w", m.op.Model, m.op.Block, m.op.Point, err)
		}

		return sunspecBool(val, m.mask), nil
	}, nil
}

// pointInt64 reads a sunspec point's raw (unscaled) value as int64.
func pointInt64(point sunspec.Point) (int64, error) {
	switch point.Type() {
	case typelabel.Bitfield16:
		return int64(point.Bitfield16()), nil
	case typelabel.Bitfield32:
		return int64(point.Bitfield32()), nil
	case typelabel.Enum16:
		return int64(point.Enum16()), nil
	case typelabel.Enum32:
		return int64(point.Enum32()), nil
	case typelabel.Int16:
		return int64(point.Int16()), nil
	case typelabel.Int32:
		return int64(point.Int32()), nil
	case typelabel.Int64:
		return point.Int64(), nil
	case typelabel.Uint16:
		return int64(point.Uint16()), nil
	case typelabel.Uint32:
		return int64(point.Uint32()), nil
	case typelabel.Uint64:
		return int64(point.Uint64()), nil
	default:
		return 0, fmt.Errorf("unsupported type: %s", point.Type())
	}
}

func sunspecBool(val int64, mask uint64) bool {
	if mask != 0 {
		return uint64(val)&mask != 0
	}
	return val != 0
}

// blockPoint reads the block and returns its point. The device lock must be held
// by the caller until the point value has been consumed or written.
func (m *ModbusSunspec) blockPoint() (block sunspec.Block, point sunspec.Point, err error) {
	defer recoverToError(&err)

	block, point, err = m.device.QueryPointAny(
		m.conn,
		m.op.Model,
		m.op.Block,
		m.op.Point,
	)
	if err != nil {
		err = fmt.Errorf("model %d block %d point %s: %w", m.op.Model, m.op.Block, m.op.Point, err)
	}

	return block, point, err
}

var _ FloatSetter = (*Modbus)(nil)

// FloatSetter executes configured modbus write operation and implements FloatSetter
func (m *ModbusSunspec) FloatSetter(_ string) (func(float64) error, error) {
	m.device.mu.Lock()
	block, point, err := m.blockPoint()
	m.device.mu.Unlock()

	if err != nil {
		return nil, err
	}

	typ := point.Type()

	return func(val float64) (err error) {
		defer recoverToError(&err)

		// setting the point and writing it must not interleave with a concurrent read
		m.device.mu.Lock()
		defer m.device.mu.Unlock()

		val = val * m.scale
		switch typ {
		case typelabel.Float32:
			point.SetFloat32(float32(val))
		case typelabel.Int16:
			point.SetValue(int16(math.Round(val)))
		case typelabel.Int32:
			point.SetValue(int32(math.Round(val)))
		case typelabel.Uint16:
			point.SetValue(uint16(math.Round(val)))
		case typelabel.Uint32:
			point.SetValue(uint32(math.Round(val)))
		default:
			return fmt.Errorf("invalid point type: %s", typ)
		}

		return block.Write(m.op.Point)
	}, nil
}

var _ IntSetter = (*Modbus)(nil)

// IntSetter executes configured modbus write operation and implements IntSetter
func (m *ModbusSunspec) IntSetter(_ string) (func(int64) error, error) {
	m.device.mu.Lock()
	block, point, err := m.blockPoint()
	m.device.mu.Unlock()

	if err != nil {
		return nil, err
	}

	typ := point.Type()

	return func(val int64) (err error) {
		defer recoverToError(&err)

		// setting the point and writing it must not interleave with a concurrent read
		m.device.mu.Lock()
		defer m.device.mu.Unlock()

		val = int64(float64(val) * m.scale)

		// SetValue is used to include the scale factor when writing
		switch typ {
		case typelabel.Bitfield16:
			point.SetBitfield16(sunspec.Bitfield16(val))
		case typelabel.Bitfield32:
			point.SetBitfield32(sunspec.Bitfield32(val))
		case typelabel.Enum16:
			point.SetEnum16(sunspec.Enum16(val))
		case typelabel.Enum32:
			point.SetEnum32(sunspec.Enum32(val))
		case typelabel.Int16:
			point.SetValue(int16(val))
		case typelabel.Int32:
			point.SetValue(int32(val))
		case typelabel.Int64:
			point.SetValue(val)
		case typelabel.Uint16:
			point.SetValue(uint16(val))
		case typelabel.Uint32:
			point.SetValue(uint32(val))
		case typelabel.Uint64:
			point.SetValue(uint64(val))
		default:
			return fmt.Errorf("invalid point type: %s", typ)
		}

		return block.Write(m.op.Point)
	}, nil
}

// sunspecDeviceTree scans the device tree, retrying when detection fails without a
// connection error: some devices answer the first requests late or out of order,
// e.g. with stale responses after idle
func sunspecDeviceTree(client gridx.Client, bo backoff.BackOff) ([]sunspec.Device, error) {
	return backoff.RetryWithData(func() ([]sunspec.Device, error) {
		devices, err := sunsdev.DeviceTree(client)
		if err != nil && !errors.Is(err, layout.ErrNotSunspecDevice) && !errors.Is(err, os.ErrDeadlineExceeded) {
			return devices, backoff.Permanent(err)
		}
		return devices, err
	}, bo)
}
