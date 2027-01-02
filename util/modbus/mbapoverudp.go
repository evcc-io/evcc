package modbus

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync"
	"time"

	gridx "github.com/grid-x/modbus"
	"github.com/volkszaehler/mbmd/meters"
)

const (
	mbapUDPTimeout = 3 * time.Second
	mbapUDPMaxSize = 260
	mbapUDPMinSize = 8 // MBAP header and function code
)

type mbapUDPTransport struct {
	address string
	timeout time.Duration
	logger  meters.Logger
	conn    net.Conn
	mu      sync.Mutex
}

func (t *mbapUDPTransport) Send(request []byte) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.conn == nil {
		conn, err := net.DialTimeout("udp", t.address, t.timeout)
		if err != nil {
			return nil, err
		}
		t.conn = conn
	}

	if t.timeout > 0 {
		if err := t.conn.SetDeadline(time.Now().Add(t.timeout)); err != nil {
			t.close()
			return nil, err
		}
	}

	if t.logger != nil {
		t.logger.Printf("modbus: send % x", request)
	}
	if _, err := t.conn.Write(request); err != nil {
		t.close()
		return nil, err
	}

	var data [mbapUDPMaxSize]byte
	for {
		n, err := t.conn.Read(data[:])
		if err != nil {
			t.close()
			return nil, err
		}

		response := append([]byte(nil), data[:n]...)
		if t.logger != nil {
			t.logger.Printf("modbus: recv % x", response)
		}

		// skip truncated, oversized and stale datagrams until the deadline, the packager would panic or reject them
		if n < mbapUDPMinSize || !bytes.Equal(response[:2], request[:2]) || int(binary.BigEndian.Uint16(response[4:])) != n-6 {
			continue
		}

		return response, nil
	}
}

func (t *mbapUDPTransport) close() {
	if t.conn != nil {
		_ = t.conn.Close()
		t.conn = nil
	}
}

type mbapUDPConnection struct {
	address   string
	client    gridx.Client
	packager  *gridx.TCPClientHandler
	transport *mbapUDPTransport
}

var _ meters.Connection = (*mbapUDPConnection)(nil)

func newMBAPOverUDP(address string) *mbapUDPConnection {
	packager := gridx.NewTCPClientHandler(address)
	transport := &mbapUDPTransport{
		address: address,
		timeout: mbapUDPTimeout,
	}

	return &mbapUDPConnection{
		address:   address,
		client:    gridx.NewClient2(packager, transport),
		packager:  packager,
		transport: transport,
	}
}

func (c *mbapUDPConnection) String() string {
	return c.address
}

func (c *mbapUDPConnection) ModbusClient() gridx.Client {
	return c.client
}

func (c *mbapUDPConnection) Logger(logger meters.Logger) {
	c.transport.mu.Lock()
	defer c.transport.mu.Unlock()
	c.transport.logger = logger
}

func (c *mbapUDPConnection) Slave(deviceID uint8) {
	c.packager.SetSlave(deviceID)
}

func (c *mbapUDPConnection) Timeout(timeout time.Duration) time.Duration {
	c.transport.mu.Lock()
	defer c.transport.mu.Unlock()

	previous := c.transport.timeout
	if timeout > 0 {
		c.transport.timeout = timeout
	}
	return previous
}

func (c *mbapUDPConnection) ConnectDelay(_ time.Duration) {}

func (c *mbapUDPConnection) Close() {
	c.transport.mu.Lock()
	defer c.transport.mu.Unlock()
	c.transport.close()
}

func (c *mbapUDPConnection) Clone(deviceID byte) meters.Connection {
	packager := c.packager.Clone()
	packager.SetSlave(deviceID)

	return &mbapUDPConnection{
		address:   c.address,
		client:    gridx.NewClient2(packager, c.transport),
		packager:  packager,
		transport: c.transport,
	}
}
