package datahub

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/packets"
	"github.com/eclipse/paho.golang/paho"
	pluginmqtt "github.com/evcc-io/evcc/plugin/mqtt"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"golang.org/x/oauth2"
)

const StreamingURL = "tls://stream-data.jlr-vcdp.com:8883"

// the broker ends sessions after one hour
const maxSession = 55 * time.Minute

type handler struct {
	fn func([]Signal)
}

// Connector shares the single streaming connection JLR allows per credential between vehicles
type Connector struct {
	mu        sync.Mutex
	log       *util.Logger
	accountID string
	user      string
	cm        *autopaho.ConnectionManager
	handlers  map[string][]*handler
}

var (
	connMu      sync.Mutex
	connections = make(map[string]*Connector)
)

// NewConnector returns the shared streaming connector for the given credentials
func NewConnector(log *util.Logger, ts oauth2.TokenSource, clientID, accountID, user string) *Connector {
	connMu.Lock()
	defer connMu.Unlock()

	key := clientID + "/" + accountID + "/" + user
	if conn, ok := connections[key]; ok {
		return conn
	}

	v := &Connector{
		log:       log,
		accountID: accountID,
		user:      user,
		handlers:  make(map[string][]*handler),
	}

	if !testing.Testing() {
		go v.run(context.Background(), ts)
	}

	connections[key] = v

	return v
}

// categories are subscribed one by one, the broker rejects wildcards
var categories = []string{"ev", "status"}

func (v *Connector) subscriptions(vin string) []paho.SubscribeOptions {
	res := make([]paho.SubscribeOptions, 0, len(categories))
	for _, c := range categories {
		res = append(res, paho.SubscribeOptions{Topic: fmt.Sprintf("account/%s/vehicles/%s/%s", v.accountID, vin, c)})
	}
	return res
}

// Subscribe registers fn for the vehicle's signals and returns a function removing it
func (v *Connector) Subscribe(vin string, fn func([]Signal)) func() {
	vin = strings.ToUpper(vin)
	h := &handler{fn: fn}

	v.mu.Lock()
	first := len(v.handlers[vin]) == 0
	v.handlers[vin] = append(v.handlers[vin], h)
	cm := v.cm
	v.mu.Unlock()

	// a vehicle added while connected is not covered by the subscriptions made on connect
	if first && cm != nil {
		go func() {
			if err := v.subscribe(context.Background(), cm, vin); err != nil {
				v.log.ERROR.Println(err)
			}
		}()
	}

	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()

		// copy, since handle may still iterate the current slice
		hs := slices.DeleteFunc(slices.Clone(v.handlers[vin]), func(el *handler) bool { return el == h })

		if len(hs) == 0 {
			delete(v.handlers, vin)
		} else {
			v.handlers[vin] = hs
		}
	}
}

func (v *Connector) vins() []string {
	v.mu.Lock()
	defer v.mu.Unlock()

	res := make([]string, 0, len(v.handlers))
	for vin := range v.handlers {
		res = append(res, vin)
	}

	return res
}

func (v *Connector) subscribe(ctx context.Context, cm *autopaho.ConnectionManager, vin string) error {
	ctx, cancel := context.WithTimeout(ctx, request.Timeout)
	defer cancel()

	res, err := cm.Subscribe(ctx, &paho.Subscribe{
		Subscriptions: v.subscriptions(vin),
	})
	if res != nil {
		for i, code := range res.Reasons {
			if code >= 0x80 && i < len(categories) {
				// 135: not authorized, the vehicle or category is not part of the configured stream
				return fmt.Errorf("subscribe %s: rejected by broker (reason %d)", categories[i], code)
			}
		}
	}
	if err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}

	v.log.DEBUG.Printf("subscribed %s", vin)

	return nil
}

func (v *Connector) run(ctx context.Context, ts oauth2.TokenSource) {
	bo := backoff.NewExponentialBackOff(backoff.WithInitialInterval(5*time.Second), backoff.WithMaxInterval(5*time.Minute), backoff.WithMaxElapsedTime(0))

	for ctx.Err() == nil {
		token, err := ts.Token()
		if err != nil {
			v.log.ERROR.Printf("token: %v", err)
			time.Sleep(bo.NextBackOff())
			continue
		}

		if err := v.runSession(ctx, token); err != nil {
			v.log.ERROR.Println(err)

			if ce, ok := errors.AsType[*autopaho.ConnackError](err); ok && (ce.ReasonCode == packets.ConnackBadUsernameOrPassword || ce.ReasonCode == packets.ConnackNotAuthorized) {
				v.log.ERROR.Println("check account id and streaming username, and that the stream is configured in the JLR portal")
			}

			time.Sleep(bo.NextBackOff())
			continue
		}

		bo.Reset()
	}
}

// runSession streams until the session must be renewed, returning nil when it was renewed in time
func (v *Connector) runSession(ctx context.Context, token *oauth2.Token) error {
	u, err := url.Parse(StreamingURL)
	if err != nil {
		return err
	}

	timeout := 30 * time.Second
	errC := make(chan error, 1)

	cm, err := pluginmqtt.Connect(ctx, autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{u},
		KeepAlive:                     60,
		CleanStartOnInitialConnection: true,
		ConnectTimeout:                timeout,
		ConnectUsername:               v.user,
		ConnectPassword:               []byte(token.AccessToken),
		// the broker drops subscriptions when the connection is lost
		OnConnectionUp: func(cm *autopaho.ConnectionManager, _ *paho.Connack) {
			go func() {
				for _, vin := range v.vins() {
					if err := v.subscribe(ctx, cm, vin); err != nil {
						select {
						case errC <- err:
						default:
						}
						return
					}
				}

				v.log.DEBUG.Println("connected streaming")
			}()
		},
		ClientConfig: paho.ClientConfig{
			// the broker expects the username as client id
			ClientID:      v.user,
			PacketTimeout: timeout,
			OnPublishReceived: pluginmqtt.OnPublish(func(m *paho.Publish) {
				v.handle(m.Topic, m.Payload)
			}),
		},
	}, timeout)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}

	v.mu.Lock()
	v.cm = cm
	v.mu.Unlock()

	defer func() {
		v.mu.Lock()
		v.cm = nil
		v.mu.Unlock()

		_ = cm.Disconnect(context.Background())
	}()

	deadline := time.Now().Add(maxSession)
	if exp := token.Expiry.Add(-time.Minute); !token.Expiry.IsZero() && exp.Before(deadline) {
		deadline = exp
	}

	expired, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	select {
	case err := <-errC:
		return err
	case <-expired.Done():
		v.log.DEBUG.Println("renewing streaming session")
		return nil
	}
}

// handle dispatches a message received on account/{account}/vehicles/{vin}/{category}
func (v *Connector) handle(topic string, payload []byte) {
	v.log.TRACE.Printf("recv %s: %s", topic, string(payload))

	segments := strings.Split(topic, "/")
	if len(segments) < 4 || segments[2] != "vehicles" {
		v.log.DEBUG.Printf("unexpected topic: %s", topic)
		return
	}

	signals, err := ParseSignals(payload)
	if err != nil {
		v.log.ERROR.Printf("%s: %v", topic, err)
		return
	}

	v.mu.Lock()
	hs := v.handlers[strings.ToUpper(segments[3])]
	v.mu.Unlock()

	for _, h := range hs {
		h.fn(signals)
	}
}
