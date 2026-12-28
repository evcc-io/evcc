package nibegw

import (
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// response creates a heat pump frame including trailing ack
func response(cmd byte, payload ...byte) []byte {
	var p []byte
	for _, b := range payload {
		p = append(p, b)
		if b == startMaster {
			p = append(p, b)
		}
	}
	b := append([]byte{0, modbus40, cmd, byte(len(p))}, p...)
	return append(append([]byte{startMaster}, b...), checksum(b), 0x06)
}

func TestFrame(t *testing.T) {
	// request and response captured from a VVM 320 compatible heat pump
	assert.Equal(t, []byte{0xC0, 0x69, 0x02, 0x4D, 0x9C, 0x7A}, readRequest(40013))

	cmd, payload, err := parse([]byte{0x5C, 0x00, 0x20, 0x6A, 0x06, 0x4D, 0x9C, 0xD1, 0x01, 0xD1, 0x01, 0x9D, 0x06})
	require.NoError(t, err)
	assert.Equal(t, byte(cmdReadResponse), cmd)
	assert.Equal(t, []byte{0x4D, 0x9C, 0xD1, 0x01, 0xD1, 0x01}, payload)

	// doubled start byte
	_, payload, err = parse(response(cmdReadResponse, 0x4D, 0x9C, 0x5C, 0x01, 0x5C, 0x5C))
	require.NoError(t, err)
	assert.Equal(t, []byte{0x4D, 0x9C, 0x5C, 0x01, 0x5C, 0x5C}, payload)

	for _, b := range [][]byte{
		nil,
		{0x5C, 0x00, 0x20, 0x6A, 0x06, 0x4D}, // truncated
		{0x5C, 0x00, 0x20, 0x6A, 0x06, 0x4D, 0x9C, 0xD1, 0x01, 0xD1, 0x01, 0x9E},                   // checksum
		{0x5C, 0x00, 0x19, 0x6A, 0x06, 0x4D, 0x9C, 0xD1, 0x01, 0xD1, 0x01, 0x9D ^ modbus40 ^ 0x19}, // other accessory
	} {
		_, _, err := parse(b)
		assert.Error(t, err)
	}
}

type pump struct {
	mu            sync.Mutex
	regs          map[uint16]uint16
	reads, writes int
	drop          int // number of requests to ignore
	readonly      bool
	onRead        func(regs map[uint16]uint16, reg uint16) // called after reading a register
}

func (p *pump) handle(b []byte) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.drop > 0 {
		p.drop--
		return nil
	}

	reg := binary.LittleEndian.Uint16(b[3:])
	if b[1] == cmdWriteRequest {
		p.writes++
		if !p.readonly {
			p.regs[reg] = binary.LittleEndian.Uint16(b[5:])
		}
		return response(0x6C, 1)
	}

	p.reads++
	v := p.regs[reg]
	if p.onRead != nil {
		p.onRead(p.regs, reg)
	}
	return response(cmdReadResponse, byte(reg), byte(reg>>8), byte(v), byte(v>>8), 0, 0)
}

func (p *pump) count() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reads, p.writes
}

func start(t *testing.T, p *pump) *Conn {
	t.Helper()

	old := exchangeTimeout
	exchangeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { exchangeTimeout = old })

	var uri []string
	var socks []*net.UDPConn
	for range 2 {
		s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		require.NoError(t, err)
		t.Cleanup(func() { s.Close() })
		socks = append(socks, s)
		uri = append(uri, s.LocalAddr().String())
	}

	for _, s := range socks {
		go func() {
			buf := make([]byte, 64)
			for {
				n, addr, err := s.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if res := p.handle(buf[:n]); res != nil {
					// broadcast for another client, always answered on the read socket
					_, _ = socks[0].WriteToUDP(response(cmdReadResponse, 1, 2, 3, 4, 0, 0), addr)
					_, _ = socks[0].WriteToUDP(res, addr)
				}
			}
		}()
	}

	c, err := NewConn(util.NewLogger("test"), uri[0], uri[1])
	require.NoError(t, err)

	return c
}

func TestRead(t *testing.T) {
	p := &pump{regs: map[uint16]uint16{40013: 348}, drop: 1} // 0x015C
	c := start(t, p)

	b, err := c.Read(40013, time.Hour)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x5C, 0x01, 0, 0}, b)

	// cached
	_, err = c.Read(40013, time.Hour)
	require.NoError(t, err)
	reads, _ := p.count()
	assert.Equal(t, 1, reads)

	// value received for another client
	b, err = c.Read(0x0201, time.Hour)
	require.NoError(t, err)
	assert.Equal(t, []byte{3, 4, 0, 0}, b)
	reads, _ = p.count()
	assert.Equal(t, 1, reads)

	// expired: served from cache and refreshed in background
	p.mu.Lock()
	p.regs[40013] = 400
	p.mu.Unlock()

	b, err = c.Read(40013, 0)
	require.NoError(t, err)
	assert.Equal(t, byte(0x5C), b[0])

	assert.Eventually(t, func() bool {
		b, err := c.Read(40013, time.Hour)
		return err == nil && b[0] == 0x90
	}, time.Second, 5*time.Millisecond)
}

func TestReadTimeout(t *testing.T) {
	c := start(t, &pump{drop: 100})
	_, err := c.Read(40013, time.Hour)
	assert.ErrorContains(t, err, "no response")
}

func TestWrite(t *testing.T) {
	p := &pump{regs: map[uint16]uint16{47011: 0}}
	c := start(t, p)

	require.NoError(t, c.Write(47011, []byte{0xFE}))
	_, writes := p.count()
	assert.Equal(t, 1, writes)

	// read back updated the cache
	b, err := c.Read(47011, time.Hour)
	require.NoError(t, err)
	assert.Equal(t, byte(0xFE), b[0])

	// unchanged value is not written
	require.NoError(t, c.Write(47011, []byte{0xFE}))
	_, writes = p.count()
	assert.Equal(t, 1, writes)

	p.mu.Lock()
	p.readonly = true
	p.mu.Unlock()
	assert.ErrorContains(t, c.Write(47011, []byte{0}), "not accepted")
}

func TestReadPair(t *testing.T) {
	const power, prio = 32486, 43086

	// switches from heating to hot water between reading priority and power
	switched := false
	p := &pump{regs: map[uint16]uint16{power: 800, prio: 30}}
	p.onRead = func(regs map[uint16]uint16, reg uint16) {
		if reg == prio && !switched {
			switched = true
			regs[power], regs[prio] = 1100, 20
		}
	}
	c := start(t, p)

	data, state, err := c.ReadPair(power, prio, time.Hour)
	require.NoError(t, err)
	assert.Equal(t, uint16(1100), binary.LittleEndian.Uint16(data))
	assert.Equal(t, byte(20), state[0])

	// prio, power, prio, power, prio
	reads, _ := p.count()
	assert.Equal(t, 5, reads)

	// single values received later must not break up the pair
	p.mu.Lock()
	p.regs[power], p.regs[prio] = 18, 10
	p.mu.Unlock()
	_, err = c.update(prio, 0)
	require.NoError(t, err)

	data, state, err = c.ReadPair(power, prio, time.Hour)
	require.NoError(t, err)
	assert.Equal(t, uint16(1100), binary.LittleEndian.Uint16(data))
	assert.Equal(t, byte(20), state[0])

	// expired: served from cache and refreshed in background as a whole
	data, state, err = c.ReadPair(power, prio, 0)
	require.NoError(t, err)
	assert.Equal(t, uint16(1100), binary.LittleEndian.Uint16(data))
	assert.Equal(t, byte(20), state[0])

	assert.Eventually(t, func() bool {
		data, state, err := c.ReadPair(power, prio, time.Hour)
		return err == nil && data[0] == 18 && state[0] == 10
	}, time.Second, 5*time.Millisecond)

	// permanently changing state
	p.mu.Lock()
	p.onRead = func(regs map[uint16]uint16, reg uint16) {
		if reg == prio {
			regs[prio]++
		}
	}
	p.mu.Unlock()
	_, err = c.updatePair(power, prio, 0)
	assert.ErrorContains(t, err, "keeps changing")
}
