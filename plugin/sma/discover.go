package sma

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/evcc-io/evcc/util"
	"gitlab.com/bboehmke/sunny"
	"golang.org/x/sync/singleflight"
)

const (
	udpTimeout = 10 * time.Second
	readTTL    = time.Minute // avoids a login per read
)

type readEntry struct {
	values    map[sunny.ValueID]any
	timestamp time.Time
}

// map of created discover instances
var (
	discoverers      = make(map[string]*Discoverer)
	discoverersMutex sync.Mutex
)

// initialize sunny logger only once
var once sync.Once

// GetDiscoverer fo the given interface
func GetDiscoverer(iface string) (*Discoverer, error) {
	// on time initialization of sunny logger
	log := util.NewLogger("sma")
	once.Do(func() {
		sunny.Log = log.TRACE
	})

	discoverersMutex.Lock()
	defer discoverersMutex.Unlock()

	// get or create discoverer
	discoverer, ok := discoverers[iface]
	if !ok {
		conn, err := sunny.NewConnection(iface)
		if err != nil {
			return nil, fmt.Errorf("connection failed: %w", err)
		}

		discoverer = &Discoverer{
			log:     log,
			conn:    conn,
			devices: make(map[uint32]*Device),
			reads:   make(map[string]readEntry),
		}

		go discoverer.run()

		discoverers[iface] = discoverer
	}
	return discoverer, nil
}

// Discoverer discovers SMA devicesBySerial in background while providing already found devicesBySerial
type Discoverer struct {
	log     *util.Logger
	conn    *sunny.Connection
	devices map[uint32]*Device
	reads   map[string]readEntry
	group   singleflight.Group
	mux     sync.RWMutex
	done    atomic.Uint32
}

func (d *Discoverer) createDevice(device *sunny.Device, password string) *Device {
	dev := &Device{
		Device: device,
		log:    d.log,
		values: util.NewMonitor[map[sunny.ValueID]any](udpTimeout),
	}
	dev.password.Store(password)
	return dev
}

func (d *Discoverer) addDevice(device *sunny.Device) {
	d.mux.Lock()
	defer d.mux.Unlock()

	if _, ok := d.devices[device.SerialNumber()]; !ok {
		d.devices[device.SerialNumber()] = d.createDevice(device, "")
	} else {
		device.Close()
	}
}

// run discover and store found devicesBySerial
func (d *Discoverer) run() {
	devices := make(chan *sunny.Device)

	go func() {
		for device := range devices {
			d.addDevice(device)
		}
	}()

	// discover devicesBySerial and wait for results
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	d.conn.DiscoverDevices(ctx, devices, "")
	close(devices)

	// mark discover as done
	d.done.Add(1)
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
	start := time.Now()
	for time.Since(start) < time.Second*3 {
		// discover done -> return immediately regardless of result
		if d.done.Load() != 0 {
			return d.get(serial, password)
		}

		// device with serial found -> return
		if device := d.get(serial, password); device != nil {
			return device
		}

		time.Sleep(time.Millisecond * 10)
	}
	return d.get(serial, password)
}

// DeviceByIP with the given serial number
func (d *Discoverer) DeviceByIP(ip, password string) (*Device, error) {
	d.mux.Lock()
	defer d.mux.Unlock()

	for _, device := range d.devices {
		if device.Address().IP.String() == ip {
			device.SetPassword(password)
			return device, nil
		}
	}

	device, err := d.conn.NewDevice(ip, password)
	if err != nil {
		return nil, fmt.Errorf("failed to get device: %w", err)
	}

	dev := d.createDevice(device, password)
	d.devices[device.SerialNumber()] = dev
	return dev, err
}

// ReadValues reads all values without changing the password of a configured device.
// Values of a polled device are reused. A masked password only works for those.
func (d *Discoverer) ReadValues(uri, password string) (map[sunny.ValueID]any, error) {
	addr, err := net.ResolveIPAddr("ip", uri)
	if err != nil {
		return nil, err
	}

	masked := password == util.RedactReplacement

	if device := d.polledDevice(addr.IP); device != nil && (masked || device.password.Load() == password) {
		return device.Values()
	}

	if masked {
		return nil, errors.New("password required")
	}

	// parallel reads share one login, as each logout may end the session of the others
	key := addr.IP.String() + "\x00" + password

	res, err, _ := d.group.Do(key, func() (any, error) {
		d.mux.RLock()
		entry, ok := d.reads[key]
		d.mux.RUnlock()
		if ok && time.Since(entry.timestamp) < readTTL {
			return entry.values, nil
		}

		device, err := d.conn.NewDevice(addr.IP.String(), password)
		if err != nil {
			return nil, err
		}
		defer device.Close()

		values, err := device.GetValues()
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

	return res.(map[sunny.ValueID]any), nil
}

func (d *Discoverer) polledDevice(ip net.IP) *Device {
	d.mux.RLock()
	defer d.mux.RUnlock()

	for _, device := range d.devices {
		if device.Address().IP.Equal(ip) && device.polled() {
			return device
		}
	}

	return nil
}
