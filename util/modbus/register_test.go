package modbus

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/grid-x/modbus"
	"github.com/stretchr/testify/require"
)

func TestLength(t *testing.T) {
	tc := []struct {
		value string
		want  uint16
	}{
		{"bool8", 1},
		{"int16", 1},
		{"float32", 2},
		{"uint64s", 4},
	}

	for _, tc := range tc {
		res, err := Register{Encoding: tc.value}.Length()
		require.NoError(t, err, tc)
		require.Equal(t, tc.want, res, tc)
	}

	// bytes encoding uses configured length
	res, err := Register{Encoding: "bytes"}.Length()
	require.NoError(t, err)
	require.Equal(t, uint16(0), res)

	res, err = Register{Encoding: "bytes", Count: 10}.Length()
	require.NoError(t, err)
	require.Equal(t, uint16(10), res)
}

func TestFuncCode(t *testing.T) {
	tc := []struct {
		typ  string
		want uint8
	}{
		{"holding", modbus.FuncCodeReadHoldingRegisters},
		{"input", modbus.FuncCodeReadInputRegisters},
		{"coil", modbus.FuncCodeReadCoils},
		{"discreteinput", modbus.FuncCodeReadDiscreteInputs},
		{"discrete", modbus.FuncCodeReadDiscreteInputs},
	}

	for _, tc := range tc {
		res, err := Register{Type: tc.typ}.FuncCode()
		require.NoError(t, err, tc)
		require.Equal(t, tc.want, res, tc)
	}

	_, err := Register{Type: "foo"}.FuncCode()
	require.Error(t, err)
}

func TestEncoding(t *testing.T) {
	v32 := math.Float32bits(float32(0x12345678))

	var b32, b32s [4]byte
	binary.BigEndian.PutUint32(b32[:], v32)
	binary.BigEndian.PutUint32(b32s[:], v32>>16|v32&0xFFFF<<16)

	var b64 [8]byte
	binary.BigEndian.PutUint64(b64[:], math.Float64bits(float64(0x12345678)))

	tc := []struct {
		r   Register
		in  float64
		out []byte
	}{
		{Register{Encoding: "int16"}, 0x1234, []byte{0x12, 0x34}},
		{Register{Encoding: "uint16"}, 0x1234, []byte{0x12, 0x34}},
		{Register{Encoding: "int32"}, 0x12345678, []byte{0x12, 0x34, 0x56, 0x78}},
		{Register{Encoding: "uint32"}, 0x12345678, []byte{0x12, 0x34, 0x56, 0x78}},
		{Register{Encoding: "int32s"}, 0x12345678, []byte{0x56, 0x78, 0x12, 0x34}},
		{Register{Encoding: "uint32s"}, 0x12345678, []byte{0x56, 0x78, 0x12, 0x34}},
		{Register{Encoding: "float32"}, 0x12345678, b32[:]},
		{Register{Encoding: "ieee754"}, 0x12345678, b32[:]},
		{Register{Encoding: "float32s"}, 0x12345678, b32s[:]},
		{Register{Encoding: "ieee754s"}, 0x12345678, b32s[:]},
		{Register{Encoding: "float64"}, 0x12345678, b64[:]},
	}

	for _, tc := range tc {
		fun, err := tc.r.EncodeFunc()
		require.NoError(t, err, tc)

		res, err := fun(tc.in)
		require.NoError(t, err, tc)
		require.Equal(t, tc.out, res, tc)
	}
}

func TestDecoding(t *testing.T) {
	tc := []struct {
		r   Register
		in  []byte
		out float64
	}{
		{Register{Decode: "float32"}, []byte{0x4b, 0x3c, 0x61, 0x4e}, 12345678},
		{Register{Decode: "float32"}, []byte{0xff, 0xff, 0xff, 0x7f}, 0}, // NaN
		{Register{Decode: "float32s"}, []byte{0x61, 0x4e, 0x4b, 0x3c}, 12345678},
		{Register{Decode: "float32s"}, []byte{0xff, 0x7f, 0xff, 0xff}, 0},    // NaN swapped
		{Register{Decode: "float32nans"}, []byte{0xff, 0xff, 0xff, 0x7f}, 0}, // NaN
		{Register{Decode: "int16nan"}, []byte{0x80, 0x00}, 0},
		{Register{Decode: "int16nan"}, []byte{0xff, 0xfe}, -2},
		{Register{Decode: "uint32nan"}, []byte{0xff, 0xff, 0xff, 0xff}, 0},
		{Register{Decode: "uint64nan"}, []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, 0},
		{Register{Decode: "uint64"}, []byte{0x00, 0x04, 0x00, 0x03, 0x00, 0x02, 0x00, 0x01}, 0x0004000300020001},
		{Register{Decode: "uint64s"}, []byte{0x00, 0x04, 0x00, 0x03, 0x00, 0x02, 0x00, 0x01}, 0x0001000200030004},
	}

	for _, tc := range tc {
		fun, err := tc.r.DecodeFunc()
		require.NoError(t, err, tc)
		require.Equal(t, tc.out, fun(tc.in), tc)
	}
}

func TestIsNaN(t *testing.T) {
	tc := []struct {
		r   Register
		in  []byte
		nan bool
	}{
		{Register{Decode: "float32nans"}, []byte{0xff, 0xff, 0xff, 0x7f}, true},
		{Register{Decode: "float32nans"}, []byte{0xaa, 0xaa, 0x42, 0x3a}, false}, // 46.67
		{Register{Decode: "float32s"}, []byte{0xff, 0xff, 0xff, 0x7f}, false},    // no sentinel without nan encoding
		{Register{Decode: "int16nan"}, []byte{0x7f, 0xff}, true},
		{Register{Decode: "uint16nan"}, []byte{0xff, 0xff}, true},
		{Register{Decode: "int32nan"}, []byte{0x80, 0x00, 0x00, 0x00}, true},
		{Register{Decode: "uint32nan"}, []byte{0x00, 0x00, 0x00, 0x01}, false},
		{Register{Decode: "uint64snan"}, []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, true},
	}

	for _, tc := range tc {
		require.Equal(t, tc.nan, tc.r.IsNaN(tc.in), tc)
	}
}
