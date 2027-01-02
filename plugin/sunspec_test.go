package plugin

import (
	"encoding/binary"
	"errors"
	"math"
	"net"
	"sync"
	"testing"

	sunspec "github.com/andig/gosunspec"
	"github.com/andig/gosunspec/memory"
	"github.com/andig/gosunspec/models/model203"
	"github.com/andig/gosunspec/models/model704"
	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sunsdev "github.com/volkszaehler/mbmd/meters/sunspec"
)

func TestSunspecBool(t *testing.T) {
	cases := []struct {
		res  int64
		mask uint64
		want bool
	}{
		{0, 0, false},
		{1, 0, true},
		{2, 0, true},
		{0b0100, 0b0010, false}, // masked-out bit
		{0b0110, 0b0010, true},  // masked-in bit
	}

	for _, c := range cases {
		if got := sunspecBool(c.res, c.mask); got != c.want {
			t.Errorf("sunspecBool(%v, %v) = %v, want %v", c.res, c.mask, got, c.want)
		}
	}
}

// newSunspecTestDevice builds an in-memory SunSpec model 704 (DER AC Controls)
// device; mbmd never touches the modbus.Client argument, so no connection is needed.
func newSunspecTestDevice(t *testing.T) (*sunspecDevice, sunspec.Block) {
	t.Helper()

	slab, err := memory.NewSlabBuilder().AddModel(model704.ModelID).Build()
	require.NoError(t, err)

	arr, err := memory.Open(slab)
	require.NoError(t, err)

	devices := arr.Collect(sunspec.AllDevices)
	require.NotEmpty(t, devices)

	block := devices[0].MustModel(sunspec.ModelId(model704.ModelID)).MustBlock(0)

	dev := &sunspecDevice{SunSpec: sunsdev.NewDevice("test")}
	require.NoError(t, dev.InitializeWithTree(devices))

	return dev, block
}

// TestSunspecBoolGetterEnum exercises BoolGetter against a real enum16 point
// (WMaxLimPctEna, SunSpec 704), the curtailment-enabled flag.
func TestSunspecBoolGetterEnum(t *testing.T) {
	dev, block := newSunspecTestDevice(t)

	for _, c := range []struct {
		val  sunspec.Enum16
		mask uint64
		want bool
	}{
		{0, 0, false},
		{1, 0, true},
		{0b11, 0b10, true},   // masked-in bit
		{0b11, 0b100, false}, // masked-out bit
	} {
		block.MustPoint(model704.WMaxLimPctEna).SetEnum16(c.val)
		require.NoError(t, block.Write(model704.WMaxLimPctEna))

		mb := &ModbusSunspec{
			device: dev,
			op:     modbus.SunSpecOperation{Model: model704.ModelID, Point: model704.WMaxLimPctEna},
			mask:   c.mask,
		}

		g, err := mb.BoolGetter()
		require.NoError(t, err)

		got, err := g()
		require.NoError(t, err)
		require.Equal(t, c.want, got, "value %v mask %v", c.val, c.mask)
	}
}

// TestSunspecBoolGetterInt exercises BoolGetter against a real scaled int-like
// point (WMaxLimPct, a uint16 with a SunSpec scale factor).
func TestSunspecBoolGetterInt(t *testing.T) {
	dev, block := newSunspecTestDevice(t)

	mb := &ModbusSunspec{
		device: dev,
		op:     modbus.SunSpecOperation{Model: model704.ModelID, Point: model704.WMaxLimPct},
	}

	g, err := mb.BoolGetter()
	require.NoError(t, err)

	block.MustPoint(model704.WMaxLimPct).SetUint16(0)
	require.NoError(t, block.Write(model704.WMaxLimPct))
	got, err := g()
	require.NoError(t, err)
	require.False(t, got)

	block.MustPoint(model704.WMaxLimPct).SetUint16(50)
	require.NoError(t, block.Write(model704.WMaxLimPct))
	got, err = g()
	require.NoError(t, err)
	require.True(t, got)
}

// TestSunspecFloatGetterNaN reports the not-implemented sentinel as api.ErrNotAvailable
// instead of zero, so a dropout does not rebase energy totals (#33820).
func TestSunspecFloatGetterNaN(t *testing.T) {
	dev, block := newSunspecTestDevice(t)

	mb := &ModbusSunspec{
		log:    util.NewLogger("test"),
		device: dev,
		op:     modbus.SunSpecOperation{Model: model704.ModelID, Point: model704.WMaxLimPct},
		scale:  1,
	}

	block.MustPoint(model704.WMaxLimPct_SF).SetScaleFactor(0)
	block.MustPoint(model704.WMaxLimPct).SetUint16(50)
	require.NoError(t, block.Write(model704.WMaxLimPct_SF, model704.WMaxLimPct))
	res, err := mb.floatGetter()
	require.NoError(t, err)
	require.Equal(t, 50.0, res)

	block.MustPoint(model704.WMaxLimPct).SetUint16(math.MaxUint16)
	require.NoError(t, block.Write(model704.WMaxLimPct))
	_, err = mb.floatGetter()
	require.ErrorIs(t, err, api.ErrNotAvailable)

	// nan option reports the sentinel as 0, as the modbus *nan encodings do
	mb.nan = true
	res, err = mb.floatGetter()
	require.NoError(t, err)
	require.Equal(t, 0.0, res)
}

// TestSunspecFloatGetterAlternative reads the next point if the first is not implemented.
func TestSunspecFloatGetterAlternative(t *testing.T) {
	dev, block := newSunspecTestDevice(t)

	mb := &ModbusSunspec{
		log:    util.NewLogger("test"),
		device: dev,
		op:     modbus.SunSpecOperation{Model: model704.ModelID, Point: model704.WMaxLimPct},
		alt:    []modbus.SunSpecOperation{{Model: model704.ModelID, Point: model704.WMaxLimPctRvrt}},
		scale:  1,
	}

	for _, c := range []struct {
		first, second uint16
		want          float64
		err           error
	}{
		{50, 60, 50, nil},
		{0, 60, 0, nil}, // zero is a valid reading
		{math.MaxUint16, 60, 60, nil},
		{math.MaxUint16, math.MaxUint16, 0, api.ErrNotAvailable},
	} {
		block.MustPoint(model704.WMaxLimPct_SF).SetScaleFactor(0)
		block.MustPoint(model704.WMaxLimPct).SetUint16(c.first)
		block.MustPoint(model704.WMaxLimPctRvrt).SetUint16(c.second)
		require.NoError(t, block.Write(model704.WMaxLimPct_SF, model704.WMaxLimPct, model704.WMaxLimPctRvrt))

		res, err := mb.floatGetter()
		require.ErrorIs(t, err, c.err)
		require.Equal(t, c.want, res)
	}
}

// TestSunspecFloatGetterNonZero reads the next point if the first is zero.
func TestSunspecFloatGetterNonZero(t *testing.T) {
	dev, block := newSunspecTestDevice(t)

	mb := &ModbusSunspec{
		log:     util.NewLogger("test"),
		device:  dev,
		op:      modbus.SunSpecOperation{Model: model704.ModelID, Point: model704.WMaxLimPct},
		alt:     []modbus.SunSpecOperation{{Model: model704.ModelID, Point: model704.WMaxLimPctRvrt}},
		scale:   1,
		nan:     true,
		nonzero: true,
	}

	for _, c := range []struct {
		first, second uint16
		want          float64
	}{
		{50, 60, 50},
		{0, 60, 60},
		{math.MaxUint16, 60, 60},
		{0, math.MaxUint16, 0},
		{0, 0, 0},
	} {
		block.MustPoint(model704.WMaxLimPct_SF).SetScaleFactor(0)
		block.MustPoint(model704.WMaxLimPct).SetUint16(c.first)
		block.MustPoint(model704.WMaxLimPctRvrt).SetUint16(c.second)
		require.NoError(t, block.Write(model704.WMaxLimPct_SF, model704.WMaxLimPct, model704.WMaxLimPctRvrt))

		res, err := mb.floatGetter()
		require.NoError(t, err)
		require.Equal(t, c.want, res)
	}
}

// TestSunspecConcurrentSharedDevice reads different points of one shared device
// tree concurrently, as the config page's parallel capability probes do.
func TestSunspecConcurrentSharedDevice(t *testing.T) {
	dev, block := newSunspecTestDevice(t)
	block.MustPoint(model704.WMaxLimPctEna).SetEnum16(1)
	block.MustPoint(model704.WMaxLimPct).SetUint16(50)
	require.NoError(t, block.Write(model704.WMaxLimPctEna))
	require.NoError(t, block.Write(model704.WMaxLimPct))

	var wg sync.WaitGroup
	for range 20 {
		for _, point := range []string{model704.WMaxLimPctEna, model704.WMaxLimPct} {
			wg.Go(func() {
				mb := &ModbusSunspec{
					device: dev,
					op:     modbus.SunSpecOperation{Model: model704.ModelID, Point: point},
				}

				g, err := mb.BoolGetter()
				assert.NoError(t, err) // require fails the test goroutine only

				_, err = g()
				assert.NoError(t, err)
			})
		}
	}
	wg.Wait()
}

func TestSunspecHasModel(t *testing.T) {
	slab, err := memory.NewSlabBuilder().AddModel(model203.ModelID).AddModel(model704.ModelID).Build()
	require.NoError(t, err)

	arr, err := memory.Open(slab)
	require.NoError(t, err)

	devices := arr.Collect(sunspec.AllDevices)
	require.NotEmpty(t, devices)

	for _, c := range []struct {
		models []int
		want   bool
	}{
		{[]int{model203.ModelID}, true},
		{[]int{model704.ModelID}, true},
		{[]int{201, 211, model203.ModelID, 213}, true},
		{[]int{201, 211, 202, 212}, false},
		{nil, false},
	} {
		var ops []modbus.SunSpecOperation
		for _, m := range c.models {
			ops = append(ops, modbus.SunSpecOperation{Model: m})
		}
		assert.Equal(t, c.want, hasSunspecModel(devices[0], ops), "models %v", c.models)
	}
}

const sunspecTestBase = 40000

// sunspecHandler serves a SunSpec register image and rejects reads touching the failing range
type sunspecHandler struct {
	mbserver.DummyHandler
	regs             []uint16
	failFrom, failTo int
}

func (h *sunspecHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	from := int(req.Addr) - sunspecTestBase
	to := from + int(req.Quantity)
	if from < 0 || to > len(h.regs) || from < h.failTo && to > h.failFrom {
		return nil, mbserver.ErrIllegalDataAddress
	}
	return h.regs[from:to], nil
}

// TestSunspecSetupError verifies that only a model missing from a complete tree is reported as not available
func TestSunspecSetupError(t *testing.T) {
	slab, err := memory.NewSlabBuilder().AddModel(model203.ModelID).Build()
	require.NoError(t, err)

	regs := make([]uint16, len(slab)/2)
	for i := range regs {
		regs[i] = binary.BigEndian.Uint16(slab[2*i:])
	}

	// marker, then common model as id, length, data
	header := 4 + int(regs[3])
	require.Equal(t, uint16(model203.ModelID), regs[header])
	data := header + 2

	for _, tc := range []struct {
		name             string
		value            string
		failFrom, failTo int
		err              string
		notAvailable     bool
	}{
		{name: "present", value: "203:W"},
		{name: "absent model", value: "201:W", err: "sunspec model not found", notAvailable: true},
		{name: "unknown point", value: "203:Foo", err: "sunspec model not found"},
		{name: "read failure", value: "203:W", err: "illegal data address", failFrom: data, failTo: data + int(regs[header+1])},
		{name: "partial tree", value: "203:W", err: "sunspec model not found", failFrom: header, failTo: len(regs)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := net.Listen("tcp", "localhost:0")
			require.NoError(t, err)
			defer l.Close()

			srv, err := mbserver.New(&sunspecHandler{regs: regs, failFrom: tc.failFrom, failTo: tc.failTo})
			require.NoError(t, err)
			require.NoError(t, srv.Start(l))
			defer func() { _ = srv.Stop() }()

			// second run uses the cached tree
			for _, run := range []string{"scanned", "cached"} {
				_, err := NewModbusSunspecFromConfig(t.Context(), map[string]any{
					"uri":   l.Addr().String(),
					"id":    1,
					"value": []string{tc.value},
				})

				if tc.err == "" {
					require.NoError(t, err, run)
					continue
				}

				require.ErrorContains(t, err, tc.err, run)
				assert.Equal(t, tc.notAvailable, errors.Is(err, api.ErrNotAvailable), run)
			}
		})
	}
}
