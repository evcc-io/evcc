package goodwe

import (
	"net"

	"github.com/evcc-io/evcc/util"
)

type Server struct {
	log       *util.Logger
	conn      *net.UDPConn
	inverters map[string]*inverter
}

type Inverter struct {
	PvPower      float64
	NetPower     float64
	BatteryPower float64
	Soc          float64
}

// inverter is shared by all meters using the same address
type inverter struct {
	monitor *util.Monitor[Inverter]
	users   int
}
