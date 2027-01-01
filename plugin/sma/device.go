package sma

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/speedwire"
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
	values *util.Monitor[map[Value]any]
	once   sync.Once

	mu       sync.Mutex
	client   *speedwire.Client // session, nil if not logged in
	password string
}

func newDevice(log *util.Logger, conn *speedwire.Conn, device speedwire.Device, password string) *Device {
	return &Device{
		Device:   device,
		log:      log,
		conn:     conn,
		values:   util.NewMonitor[map[Value]any](udpTimeout),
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

// polled returns true if values have been received
func (d *Device) polled() bool {
	select {
	case <-d.values.Done():
		return true
	default:
		return false
	}
}

// Run starts the receive loop once per device
func (d *Device) Run() {
	d.once.Do(d.run)
}

func (d *Device) run() {
	for range time.Tick(updateInterval) {
		if err := d.UpdateValues(); err != nil {
			d.log.ERROR.Println(err)
		}
	}
}

// UpdateValues reads all values from the device
func (d *Device) UpdateValues() error {
	res, err := d.readValues()
	if err == nil {
		d.values.SetFunc(func(state map[Value]any) map[Value]any {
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
func (d *Device) Values() (map[Value]any, error) {
	var res map[Value]any
	err := d.values.GetFunc(func(state map[Value]any) {
		res = maps.Clone(state)
	})

	return res, err
}

func (d *Device) readValues() (map[Value]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()

	if d.EnergyMeter {
		return d.readTelegram(ctx)
	}

	return d.readInverter(ctx)
}

// readTelegram waits for the next telegram of the energy meter
func (d *Device) readTelegram(ctx context.Context) (map[Value]any, error) {
	for t := range d.conn.EnergyMeters(ctx) {
		if t.Source.Equal(d.Addr.IP) {
			return convertTelegram(t), nil
		}
	}

	return nil, fmt.Errorf("energy meter %s: %w", d.Addr.IP, api.ErrTimeout)
}

func (d *Device) readInverter(ctx context.Context) (map[Value]any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.openSession(ctx); err != nil {
		return nil, fmt.Errorf("%s: %w", d.Addr.IP, err)
	}

	var (
		answered bool
		lastErr  error
	)

	records := make(map[lriKey][]proto.Record)

	for _, r := range requests {
		reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		res, err := d.client.Read(reqCtx, r.object, uint32(r.first)<<8, uint32(r.last)<<8|0xFF)
		cancel()

		// devices don't support all ranges
		if err != nil {
			lastErr = err
			d.log.TRACE.Printf("%s: %04X:%04X: %v", d.Addr.IP, r.object, r.first, err)

			if errors.Is(err, speedwire.ErrLoginFailed) || errors.Is(err, speedwire.ErrLoginRequired) || ctx.Err() != nil {
				break
			}
			continue
		}

		answered = true
		for _, rec := range res {
			key := lriKey{r.object, rec.LRI}
			records[key] = append(records[key], rec)
		}
	}

	if !answered {
		d.closeSession()
		return nil, fmt.Errorf("%s: %w", d.Addr.IP, lastErr)
	}

	return convertRecords(records), nil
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

// AsFloat converts a value to float64, missing values are zero
func AsFloat(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case nil:
		return 0
	default:
		util.NewLogger("sma").WARN.Printf("unknown value type: %T", value)
		return 0
	}
}

// AsEnergy converts an energy counter, reporting a counter without valid reading as unavailable instead of zero
func AsEnergy(values map[Value]any, id Value) (float64, error) {
	v, ok := values[id]
	if !ok {
		return 0, api.ErrNotAvailable
	}

	return AsFloat(v), nil
}
