package sma

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/speedwire"
	"github.com/evcc-io/speedwire/measurement"
	"github.com/evcc-io/speedwire/proto"
)

const (
	updateInterval = 5 * time.Second
	updateTimeout  = 4 * time.Second // all requests of an update
	requestTimeout = time.Second     // single request including resend
	loginAttempts  = 3
)

// Device holds information for a Device and provides interface to get values
type Device struct {
	speedwire.Device

	log    *util.Logger
	conn   *speedwire.Conn
	values *util.Monitor[map[measurement.Value]float64]

	usersMu sync.Mutex // separate, mu is held while reading
	users   int
	cancel  context.CancelFunc

	mu       sync.Mutex
	client   *speedwire.Client // session, nil if not logged in
	password string
	last     readResult
}

// readResult is the outcome of the most recent inverter read
type readResult struct {
	values map[measurement.Value]float64
	err    error
	time   time.Time
}

func newDevice(log *util.Logger, conn *speedwire.Conn, device speedwire.Device, password string) *Device {
	return &Device{
		Device:   device,
		log:      log,
		conn:     conn,
		values:   util.NewMonitor[map[measurement.Value]float64](udpTimeout),
		password: password,
	}
}

// Address returns the device address
func (d *Device) Address() *net.UDPAddr {
	return d.Addr
}

// SerialNumber returns the device serial number
func (d *Device) SerialNumber() uint32 {
	return d.ID.Serial
}

// IsEnergyMeter returns true for energy meters and home managers
func (d *Device) IsEnergyMeter() bool {
	return d.EnergyMeter
}

// SetPassword sets the password for device communication
func (d *Device) SetPassword(password string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.password != password {
		d.password = password
		d.last = readResult{}
		d.closeSession()
	}
}

func (d *Device) hasPassword(password string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.password == password
}

// Close logs out. The session is opened again by the next update.
func (d *Device) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.closeSession()
}

func (d *Device) closeSession() {
	if d.client != nil {
		d.client.Close()
		d.client = nil
	}
}

// polled returns true if the device is in use and values have been received
func (d *Device) polled() bool {
	d.usersMu.Lock()
	users := d.users
	d.usersMu.Unlock()

	if users == 0 {
		return false
	}

	select {
	case <-d.values.Done():
		return true
	default:
		return false
	}
}

// Run starts the receive loop once per device. The loop ends when the last context using the device is done
func (d *Device) Run(ctx context.Context) {
	d.usersMu.Lock()
	defer d.usersMu.Unlock()

	if d.users++; d.users == 1 {
		runCtx, cancel := context.WithCancel(context.Background())
		d.cancel = cancel
		go d.run(runCtx)
	}

	context.AfterFunc(ctx, d.release)
}

func (d *Device) release() {
	d.usersMu.Lock()
	defer d.usersMu.Unlock()

	if d.users--; d.users == 0 {
		d.cancel()
	}
}

func (d *Device) run(ctx context.Context) {
	// devices only allow for a limited number of sessions
	defer d.Close()

	tick := time.NewTicker(updateInterval)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := d.UpdateValues(); err != nil {
				d.log.ERROR.Println(err)
			}
		}
	}
}

// UpdateValues reads all values from the device
func (d *Device) UpdateValues() error {
	res, err := d.readValues()
	if err == nil {
		d.values.SetFunc(func(state map[measurement.Value]float64) map[measurement.Value]float64 {
			if state == nil {
				return res
			}

			maps.Copy(state, res)
			return state
		})
	}

	return err
}

// Values returns the most recent values
func (d *Device) Values() (map[measurement.Value]float64, error) {
	var res map[measurement.Value]float64
	err := d.values.GetFunc(func(state map[measurement.Value]float64) {
		res = maps.Clone(state)
	})

	return res, err
}

// ValuesFor returns the most recent values including the given one. Values not part of the update are read from the device
func (d *Device) ValuesFor(value measurement.Value) (map[measurement.Value]float64, error) {
	// energy meters don't answer requests
	if r, ok := ownRequest(value); ok && !d.EnergyMeter {
		return d.readRequest(r)
	}

	return d.Values()
}

// AllValues returns the most recent values including those not part of the update
func (d *Device) AllValues() (map[measurement.Value]float64, error) {
	res, err := d.Values()
	if err != nil || d.EnergyMeter {
		return res, err
	}

	for _, r := range measurement.ExtraRequests {
		values, err := d.readRequest(r)
		if err != nil {
			// devices don't support all ranges
			d.log.TRACE.Println(err)
			continue
		}
		maps.Copy(res, values)
	}

	return res, nil
}

// ownRequest returns the request for a value that is not part of the update
func ownRequest(value measurement.Value) (measurement.Request, bool) {
	r, ok := value.Request()
	return r, ok && !slices.Contains(measurement.Requests, r)
}

func (d *Device) readRequest(r measurement.Request) (map[measurement.Value]float64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()

	if err := d.openSession(ctx); err != nil {
		return nil, fmt.Errorf("%s: %w", d.Addr.IP, err)
	}

	res, err := d.client.Read(ctx, r.Object, uint32(r.First)<<8, uint32(r.Last)<<8|0xFF)
	if err != nil {
		if errors.Is(err, speedwire.ErrLoginFailed) || errors.Is(err, speedwire.ErrLoginRequired) {
			d.closeSession()
		}
		return nil, fmt.Errorf("%s: %04X:%04X: %w", d.Addr.IP, r.Object, r.First, err)
	}

	records := make(map[measurement.Key][]proto.Record)
	addRecords(records, r, res)

	return measurement.FromRecords(records), nil
}

func addRecords(records map[measurement.Key][]proto.Record, r measurement.Request, res []proto.Record) {
	for _, rec := range res {
		key := measurement.Key{Object: r.Object, LRI: rec.LRI}
		records[key] = append(records[key], rec)
	}
}

func (d *Device) readValues() (map[measurement.Value]float64, error) {
	if d.EnergyMeter {
		return d.readTelegram()
	}

	return d.readInverter()
}

// readTelegram waits for the next telegram of the energy meter
func (d *Device) readTelegram() (map[measurement.Value]float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()

	for t := range d.conn.EnergyMeters(ctx) {
		if t.Source.Equal(d.Addr.IP) {
			return measurement.FromTelegram(t), nil
		}
	}

	return nil, fmt.Errorf("no telegrams received from energy meter %s, check multicast: %w", d.Addr.IP, api.ErrTimeout)
}

func (d *Device) readInverter() (map[measurement.Value]float64, error) {
	start := time.Now()

	d.mu.Lock()
	defer d.mu.Unlock()

	// unless read by another meter of the same device while waiting
	if !d.last.time.After(start) {
		values, err := d.readRequests()
		d.last = readResult{values, err, time.Now()}
	}

	return maps.Clone(d.last.values), d.last.err
}

// readRequests reads all requests within a session
func (d *Device) readRequests() (map[measurement.Value]float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()

	if err := d.openSession(ctx); err != nil {
		return nil, fmt.Errorf("%s: %w", d.Addr.IP, err)
	}

	var (
		answered bool
		lastErr  error
	)

	records := make(map[measurement.Key][]proto.Record)

	for _, r := range measurement.Requests {
		reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		res, err := d.client.Read(reqCtx, r.Object, uint32(r.First)<<8, uint32(r.Last)<<8|0xFF)
		cancel()

		// devices don't support all ranges
		if err != nil {
			lastErr = err
			d.log.TRACE.Printf("%s: %04X:%04X: %v", d.Addr.IP, r.Object, r.First, err)

			// don't pass off a partial update as complete
			if errors.Is(err, speedwire.ErrLoginFailed) || errors.Is(err, speedwire.ErrLoginRequired) {
				d.closeSession()
				return nil, fmt.Errorf("%s: login lost: %w", d.Addr.IP, err)
			}
			if ctx.Err() != nil {
				if !answered {
					d.closeSession()
				}
				return nil, fmt.Errorf("%s: incomplete update: %w", d.Addr.IP, err)
			}
			continue
		}

		answered = true
		addRecords(records, r, res)
	}

	if !answered {
		d.closeSession()
		return nil, fmt.Errorf("%s: %w", d.Addr.IP, lastErr)
	}

	return measurement.FromRecords(records), nil
}

// openSession logs in unless there already is a session, which the client renews on its own
func (d *Device) openSession(ctx context.Context) error {
	if d.client != nil {
		return nil
	}

	client, err := speedwire.Dial(ctx, d.conn, d.Addr.IP.String())
	if err != nil {
		return err
	}

	for range loginAttempts {
		if err = client.Login(ctx, speedwire.LevelUser, d.password); err == nil {
			d.client = client
			return nil
		}
		if !errors.Is(err, speedwire.ErrLoginFailed) {
			break
		}
	}

	client.Close()
	return err
}

// AsEnergy converts an energy counter, reporting a counter without valid reading as unavailable instead of zero
func AsEnergy(values map[measurement.Value]float64, id measurement.Value) (float64, error) {
	v, ok := values[id]
	if !ok {
		return 0, api.ErrNotAvailable
	}

	return v, nil
}
