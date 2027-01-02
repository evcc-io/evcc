package sma

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/evcc-io/evcc/cmd/shutdown"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/speedwire"
	"github.com/evcc-io/speedwire/measurement"
	"golang.org/x/sync/singleflight"
)

const (
	udpTimeout      = 10 * time.Second
	discoverTimeout = 3 * time.Second
	identifyTimeout = 6 * time.Second // Home Managers without multicast are only heard every 5s
	readTTL         = time.Minute     // avoids a login per read
)

type readEntry struct {
	values    map[measurement.Value]float64
	timestamp time.Time
}

// map of created discover instances
var (
	discoverers      = make(map[string]*Discoverer)
	discoverersMutex sync.Mutex
)

// GetDiscoverer fo the given interface
func GetDiscoverer(iface string) (*Discoverer, error) {
	log := util.NewLogger("sma")

	discoverersMutex.Lock()
	defer discoverersMutex.Unlock()

	// get or create discoverer
	discoverer, ok := discoverers[iface]
	if !ok {
		conn, err := speedwire.Listen(iface, speedwire.WithLogger(log.TRACE))
		if err != nil {
			return nil, fmt.Errorf("connection failed: %w", err)
		}

		discoverer = &Discoverer{
			log:     log,
			conn:    conn,
			devices: make(map[uint32]*Device),
			reads:   make(map[string]readEntry),
			done:    make(chan struct{}),
		}

		go discoverer.run()

		// devices only allow for a limited number of sessions
		shutdown.Register(discoverer.closeDevices)

		discoverers[iface] = discoverer
	}
	return discoverer, nil
}

// Discoverer discovers SMA devicesBySerial in background while providing already found devicesBySerial
type Discoverer struct {
	log     *util.Logger
	conn    *speedwire.Conn
	devices map[uint32]*Device
	reads   map[string]readEntry
	group   singleflight.Group
	mux     sync.RWMutex
	readMux sync.Mutex    // a logout may end the session of parallel reads
	done    chan struct{} // closed when discovery has finished
}

func (d *Discoverer) closeDevices() {
	d.mux.RLock()
	defer d.mux.RUnlock()

	for _, device := range d.devices {
		device.Close()
	}
}

// run discover and store found devicesBySerial
func (d *Discoverer) run() {
	defer close(d.done)

	ctx, cancel := context.WithTimeout(context.Background(), discoverTimeout)
	defer cancel()

	devices, err := d.conn.Discover(ctx)
	if err != nil {
		d.log.ERROR.Println("discover:", err)
		return
	}

	d.mux.Lock()
	defer d.mux.Unlock()

	for _, device := range devices {
		if _, ok := d.devices[device.ID.Serial]; !ok {
			d.devices[device.ID.Serial] = newDevice(d.log, d.conn, device, "")
		}
	}
}

func (d *Discoverer) get(serial uint32, password string) *Device {
	d.mux.RLock()
	defer d.mux.RUnlock()

	device := d.devices[serial]
	if device != nil {
		device.SetPassword(password)
	}
	return device
}

// DeviceBySerial with the given serial number
func (d *Discoverer) DeviceBySerial(serial uint32, password string) *Device {
	if device := d.get(serial, password); device != nil {
		return device
	}

	<-d.done

	return d.get(serial, password)
}

// DeviceByIP with the given IP address or hostname
func (d *Discoverer) DeviceByIP(uri, password string) (*Device, error) {
	addr, err := net.ResolveIPAddr("ip4", uri)
	if err != nil {
		return nil, err
	}

	if device := d.getByIP(addr.IP, password); device != nil {
		return device, nil
	}

	// not locked, unreachable devices must not delay the others
	info, err := d.identify(addr.IP)
	if err != nil {
		return nil, fmt.Errorf("failed to get device: %w", err)
	}

	d.mux.Lock()
	defer d.mux.Unlock()

	// added in the meantime
	if device, ok := d.devices[info.ID.Serial]; ok {
		device.SetPassword(password)
		return device, nil
	}

	device := newDevice(d.log, d.conn, info, password)
	d.devices[info.ID.Serial] = device
	return device, nil
}

func (d *Discoverer) getByIP(ip net.IP, password string) *Device {
	d.mux.RLock()
	defer d.mux.RUnlock()

	for _, device := range d.devices {
		if device.Addr.IP.Equal(ip) {
			device.SetPassword(password)
			return device
		}
	}

	return nil
}

func (d *Discoverer) identify(ip net.IP) (speedwire.Device, error) {
	ctx, cancel := context.WithTimeout(context.Background(), identifyTimeout)
	defer cancel()

	return d.conn.Identify(ctx, ip.String())
}

// ReadValues reads values including the given one without changing the password of a configured device.
// Values of a polled device are reused. A masked password only works for those.
func (d *Discoverer) ReadValues(uri, password string, value measurement.Value) (map[measurement.Value]float64, error) {
	addr, err := net.ResolveIPAddr("ip4", uri)
	if err != nil {
		return nil, err
	}

	masked := password == util.RedactReplacement

	if device := d.polledDevice(addr.IP); device != nil && (masked || device.hasPassword(password)) {
		return device.ValuesFor(value)
	}

	if masked {
		return nil, errors.New("password required")
	}

	// parallel reads share one login
	key := addr.IP.String() + "\x00" + password

	// an SMA datapoint only needs a single request
	request, single := value.Request()
	if single {
		key += fmt.Sprintf("\x00%04X:%04X", request.Object, request.First)
	}

	res, err, _ := d.group.Do(key, func() (any, error) {
		d.mux.RLock()
		entry, ok := d.reads[key]
		d.mux.RUnlock()
		if ok && time.Since(entry.timestamp) < readTTL {
			return entry.values, nil
		}

		info, err := d.identify(addr.IP)
		if err != nil {
			return nil, err
		}

		d.readMux.Lock()
		defer d.readMux.Unlock()

		device := newDevice(d.log, d.conn, info, password)
		defer device.Close()

		var values map[measurement.Value]float64
		if single && !info.EnergyMeter {
			values, err = device.readRequest(request)
		} else {
			values, err = device.readValues()
		}
		if err != nil {
			return nil, err
		}

		d.mux.Lock()
		d.reads[key] = readEntry{values: values, timestamp: time.Now()}
		d.mux.Unlock()

		return values, nil
	})
	if err != nil {
		return nil, err
	}

	return res.(map[measurement.Value]float64), nil
}

func (d *Discoverer) polledDevice(ip net.IP) *Device {
	d.mux.RLock()
	defer d.mux.RUnlock()

	for _, device := range d.devices {
		if device.Addr.IP.Equal(ip) && device.polled() {
			return device
		}
	}

	return nil
}
