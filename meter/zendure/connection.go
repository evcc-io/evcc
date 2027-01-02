package zendure

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/evcc-io/evcc/plugin/mqtt"
	"github.com/evcc-io/evcc/util"
)

var (
	mu          sync.Mutex
	connections = make(map[string]*Connection)
)

type Connection struct {
	log    *util.Logger
	data   *util.Monitor[Data]
	serial string
	users  int
	close  func() error
}

// NewConnection returns the shared connection of the device. It is closed when the last context using it is done
func NewConnection(ctx context.Context, region, account, serial string, timeout time.Duration) (*Connection, error) {
	mu.Lock()
	defer mu.Unlock()

	key := account + serial
	if conn, ok := connections[key]; ok {
		conn.use(ctx, key)
		return conn, nil
	}

	log := util.NewLogger("zendure")
	res, err := MqttCredentials(log, region, account, serial)
	if err != nil {
		return nil, err
	}

	client, err := mqtt.NewClient(
		log,
		net.JoinHostPort(res.Data.MqttUrl, strconv.Itoa(res.Data.Port)), res.Data.AppKey, res.Data.Secret,
		"", 0, false, "", "", "",
	)
	if err != nil {
		return nil, err
	}

	conn := &Connection{
		log:    log,
		data:   util.NewMonitor[Data](timeout),
		serial: serial,
		close:  client.Close,
	}

	topic := res.Data.AppKey + "/#"
	if err := client.Listen(context.Background(), topic, conn.handler); err != nil {
		_ = client.Close()
		return nil, err
	}

	connections[key] = conn
	conn.use(ctx, key)

	return conn, nil
}

// use counts a user of the connection until ctx is done, must be called with lock held
func (c *Connection) use(ctx context.Context, key string) {
	c.users++

	context.AfterFunc(ctx, func() {
		mu.Lock()
		c.users--
		last := c.users == 0
		if last {
			delete(connections, key)
		}
		mu.Unlock()

		if !last {
			return
		}

		// disconnect outside the lock, it waits for the broker
		if err := c.close(); err != nil {
			c.log.DEBUG.Printf("disconnect: %v", err)
		}
	})
}

func (c *Connection) handler(data string) {
	var res Payload
	if err := json.Unmarshal([]byte(data), &res); err != nil {
		c.log.ERROR.Println(err)
		return
	}

	if res.Data == nil || res.Sn != c.serial {
		return
	}

	c.data.SetFunc(func(v Data) Data {
		// messages are partial, update only the values they contain, including zeros
		if err := json.Unmarshal([]byte(data), &v); err != nil {
			c.log.ERROR.Println(err)
		}

		return v
	})
}

func (c *Connection) Data() (Data, error) {
	return c.data.Get()
}
