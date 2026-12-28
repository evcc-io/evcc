// Package nibegw implements the NibeGW UDP protocol. A NibeGW gateway (e.g. ESPHome with
// the esphome-nibe component) emulates the MODBUS 40 accessory on the RS485 bus of NIBE
// F-series heat pumps and forwards raw frames to its UDP clients.
package nibegw

import (
	"bytes"
	"encoding/binary"
	"errors"
)

const (
	startMaster = 0x5C
	startSlave  = 0xC0
	modbus40    = 0x20

	cmdReadRequest  = 0x69
	cmdReadResponse = 0x6A
	cmdWriteRequest = 0x6B
)

var errFrame = errors.New("invalid frame")

func checksum(b []byte) byte {
	var res byte
	for _, v := range b {
		res ^= v
	}
	// the heat pump never sends its start byte as checksum
	if res == startMaster {
		return 0xC5
	}
	return res
}

func request(cmd byte, payload []byte) []byte {
	b := append([]byte{startSlave, cmd, byte(len(payload))}, payload...)
	return append(b, checksum(b))
}

func readRequest(reg uint16) []byte {
	return request(cmdReadRequest, binary.LittleEndian.AppendUint16(nil, reg))
}

func writeRequest(reg uint16, val []byte) []byte {
	payload := make([]byte, 6)
	binary.LittleEndian.PutUint16(payload, reg)
	copy(payload[2:], val)
	return request(cmdWriteRequest, payload)
}

// parse returns command and payload of a heat pump frame addressed to the MODBUS 40
// accessory: 5C 00 20 cmd len payload checksum [ack]
func parse(b []byte) (byte, []byte, error) {
	if len(b) < 6 || b[0] != startMaster || b[1] != 0 || b[2] != modbus40 {
		return 0, nil, errFrame
	}

	end := 5 + int(b[4])
	if len(b) <= end || checksum(b[1:end]) != b[end] {
		return 0, nil, errFrame
	}

	// start bytes inside the payload are sent twice
	return b[3], bytes.ReplaceAll(b[5:end], []byte{startMaster, startMaster}, []byte{startMaster}), nil
}
