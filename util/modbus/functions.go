package modbus

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v4"
	gridx "github.com/grid-x/modbus"
)

func Backoff() *backoff.ExponentialBackOff {
	return backoff.NewExponentialBackOff(backoff.WithInitialInterval(20*time.Millisecond), backoff.WithMaxElapsedTime(10*time.Second))
}

// IsException reports whether err is a Modbus exception response from the device
func IsException(err error) bool {
	_, ok := errors.AsType[*gridx.Error](err)
	return ok
}

// DecodeMask converts a bit mask in decimal or hex format to uint64
func DecodeMask(mask string) (uint64, error) {
	mask = strings.ToLower(mask)

	if mask == "" {
		return 0, errors.New("mask is required")
	}

	if strings.HasPrefix(mask, "0x") {
		if len(mask) < 3 {
			return 0, fmt.Errorf("invalid mask: %s", mask)
		}

		b, err := hex.DecodeString(mask[2:])
		if err != nil {
			return 0, fmt.Errorf("invalid mask: %w", err)
		}

		var u uint64
		for _, v := range b {
			u = u<<8 | uint64(v)
		}

		return u, nil
	}

	return strconv.ParseUint(mask, 10, 64)
}

// decodeBool8 converts a masked uint1 to a bool
func decodeBool8(b []byte) float64 {
	u := b[0]
	if u > 0 {
		return 1
	}
	return 0
}

// decodeBool16 converts a masked uint16 to a bool
func decodeBool16(mask uint64) func(b []byte) float64 {
	return func(b []byte) float64 {
		u := binary.BigEndian.Uint16(b)
		if mask > 0 {
			u &= uint16(mask)
		}
		if u > 0 {
			return 1
		}
		return 0
	}
}

// uint64LswFirst decodes a uint64 stored in little-endian word order (LSW first)
func uint64LswFirst(b []byte) uint64 {
	return uint64(binary.BigEndian.Uint16(b)) |
		uint64(binary.BigEndian.Uint16(b[2:]))<<16 |
		uint64(binary.BigEndian.Uint16(b[4:]))<<32 |
		uint64(binary.BigEndian.Uint16(b[6:]))<<48
}

// isNaN compares the raw register bytes, read as one big-endian value, against the sentinels
func isNaN(b []byte, nan []uint64) bool {
	if len(nan) == 0 || len(b) > 8 {
		return false
	}
	var u uint64
	for _, c := range b {
		u = u<<8 | uint64(c)
	}
	return slices.Contains(nan, u)
}

func decodeNaN(f func(b []byte) float64, nan []uint64) func(b []byte) float64 {
	return func(b []byte) float64 {
		if isNaN(b, nan) {
			return 0
		}
		return f(b)
	}
}
