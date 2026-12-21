package datahub

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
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

const (
	// the broker ends connections after one hour
	maxSession = 55 * time.Minute

	// the broker keeps the session and queues QoS 1 messages while disconnected, e.g. during token renewal
	sessionExpiry = 3600

	// streamed data may be outdated after a longer outage
	outageGrace = time.Minute
)

// categories are subscribed one by one, the broker rejects wildcards
var categories = []string{"ev", "status"}

type handler struct {
	fn func([]Signal)
}

// session is the active broker connection
type session struct {
	cm   *autopaho.ConnectionManager
	errC chan error
}

// fail ends the session, it is renewed and all vehicles are resubscribed
func (s *session) fail(err error) {
	select {
	case s.errC <- err:
	default:
	}
}

// Connector shares the single streaming connection JLR allows per credential between vehicles.
// It is connected while at least one vehicle is subscribed.
type Connector struct {
	mu        sync.Mutex
	log       *util.Logger
	ts        oauth2.TokenSource
	accountID string
	user      string
	handlers  map[string][]*handler
	session   *session
	cancel    context.CancelFunc
	done      chan struct{}
	lost      time.Time // messages may have been missed before
	down      time.Time // disconnected since
}

var (
	connMu      sync.Mutex
	connections = make(map[string]*Connector)
)

// fingerprint identifies the key, so a changed key is not served by a connector holding the previous one
func fingerprint(key *rsa.PrivateKey) string {
	if key == nil {
		return ""
	}

	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:8])
}

// NewConnector returns the shared streaming connector for the given credentials
func NewConnector(log *util.Logger, clientID string, key *rsa.PrivateKey, accountID, user string) *Connector {
	connMu.Lock()
	defer connMu.Unlock()

	id := strings.Join([]string{clientID, accountID, user, fingerprint(key)}, "/")
	if conn, ok := connections[id]; ok {
		return conn
	}

	v := &Connector{
		log:       log,
		ts:        NewIdentity(log, clientID, key),
		accountID: accountID,
		user:      user,
		handlers:  make(map[string][]*handler),
	}

	connections[id] = v

	return v
}

// Current reports whether data received at the given time is still current,
// i.e. no messages were lost since and the stream is not down for long
func (v *Connector) Current(received time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()

	if received.Before(v.lost) {
		return false
	}

	return v.down.IsZero() || time.Since(v.down) < outageGrace
}

// disconnected marks the stream down, must be called with lock held
func (v *Connector) disconnected() {
	v.session = nil
	if v.down.IsZero() {
		v.down = time.Now()
	}
}

func (v *Connector) subscriptions(vin string) []paho.SubscribeOptions {
	res := make([]paho.SubscribeOptions, 0, len(categories))
	for _, c := range categories {
		res = append(res, paho.SubscribeOptions{Topic: fmt.Sprintf("account/%s/vehicles/%s/%s", v.accountID, vin, c), QoS: 1})
	}
	return res
}

// Subscribe registers fn for the vehicle's signals and returns a function removing it
func (v *Connector) Subscribe(vin string, fn func([]Signal)) func() {
	vin = strings.ToUpper(vin)
	h := &handler{fn: fn}

	v.mu.Lock()
	defer v.mu.Unlock()

	first := len(v.handlers[vin]) == 0
	v.handlers[vin] = append(v.handlers[vin], h)

	// a vehicle added while connected is not covered by the subscriptions made on connect
	if s := v.session; first && s != nil {
		go v.subscribe(context.Background(), s, vin)
	}

	if v.cancel == nil {
		v.start()
	}

	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()

		// copy, since handle may still iterate the current slice
		hs := slices.DeleteFunc(slices.Clone(v.handlers[vin]), func(el *handler) bool { return el == h })

		if len(hs) > 0 {
			v.handlers[vin] = hs
			return
		}

		delete(v.handlers, vin)

		// release the connection for other clients of the credential
		if len(v.handlers) == 0 && v.cancel != nil {
			v.cancel()
			v.cancel = nil
		}
	}
}

// start runs the connection, must be called with lock held
func (v *Connector) start() {
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel

	prev := v.done
	done := make(chan struct{})
	v.done = done

	if testing.Testing() {
		close(done)
		return
	}

	go func() {
		defer close(done)

		// the broker allows a single connection, wait for a stopped one to disconnect
		if prev != nil {
			<-prev
		}

		v.run(ctx)
	}()
}

// subscribe subscribes the vehicle's categories. A rejected vehicle is logged, other failures renew the session.
func (v *Connector) subscribe(ctx context.Context, s *session, vin string) {
	ctx, cancel := context.WithTimeout(ctx, request.Timeout)
	defer cancel()

	res, err := s.cm.Subscribe(ctx, &paho.Subscribe{
		Subscriptions: v.subscriptions(vin),
	})

	if res != nil {
		for i, code := range res.Reasons {
			if code >= 0x80 && i < len(categories) {
				// 135: not authorized, the vehicle or category is not part of the configured stream
				v.log.ERROR.Printf("subscribe %s: rejected by broker (reason %d), check the stream configuration in the JLR portal", categories[i], code)
				return
			}
		}
	}

	if err != nil {
		s.fail(fmt.Errorf("subscribe: %w", err))
		return
	}

	v.log.DEBUG.Println("subscribed vehicle")
}

func (v *Connector) run(ctx context.Context) {
	bo := backoff.NewExponentialBackOff(backoff.WithInitialInterval(5*time.Second), backoff.WithMaxInterval(5*time.Minute), backoff.WithMaxElapsedTime(0))

	wait := func() {
		select {
		case <-ctx.Done():
		case <-time.After(bo.NextBackOff()):
		}
	}

	for ctx.Err() == nil {
		token, err := v.ts.Token()
		if err != nil {
			v.log.ERROR.Printf("token: %v", err)
			wait()
			continue
		}

		if err := v.runSession(ctx, token); err != nil {
			v.log.ERROR.Println(err)

			if ce, ok := errors.AsType[*autopaho.ConnackError](err); ok && (ce.ReasonCode == packets.ConnackBadUsernameOrPassword || ce.ReasonCode == packets.ConnackNotAuthorized) {
				v.log.ERROR.Println("check client id and account id, and that the stream is activated in the JLR portal")
			}

			wait()
			continue
		}

		bo.Reset()
	}
}

// runSession streams until the session must be renewed, returning nil when it was renewed in time or stopped
func (v *Connector) runSession(ctx context.Context, token *oauth2.Token) error {
	u, err := url.Parse(StreamingURL)
	if err != nil {
		return err
	}

	timeout := 30 * time.Second
	errC := make(chan error, 1)

	disconnected := func() {
		v.mu.Lock()
		v.disconnected()
		v.mu.Unlock()
	}
	defer disconnected()

	cm, err := pluginmqtt.Connect(ctx, autopaho.ClientConfig{
		ServerUrls: []*url.URL{u},
		KeepAlive:  60,
		// the broker session survives token renewal, messages published meanwhile are delivered on reconnect
		CleanStartOnInitialConnection: false,
		SessionExpiryInterval:         sessionExpiry,
		ConnectTimeout:                timeout,
		ConnectUsername:               v.user,
		ConnectPassword:               []byte(token.AccessToken),
		OnConnectionUp: func(cm *autopaho.ConnectionManager, ca *paho.Connack) {
			s := &session{cm: cm, errC: errC}

			// vehicles subscribing from now on see the session, the others are (re)subscribed here
			v.mu.Lock()
			v.session = s
			v.down = time.Time{}
			if !ca.SessionPresent {
				v.lost = time.Now()
			}
			vins := make([]string, 0, len(v.handlers))
			for vin := range v.handlers {
				vins = append(vins, vin)
			}
			v.mu.Unlock()

			go func() {
				for _, vin := range vins {
					v.subscribe(ctx, s, vin)
				}
				v.log.DEBUG.Printf("connected streaming (session resumed: %v)", ca.SessionPresent)
			}()
		},
		OnConnectionDown: func() bool {
			disconnected()
			return true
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

	defer func() { _ = cm.Disconnect(context.Background()) }()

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
		if ctx.Err() == nil {
			v.log.DEBUG.Println("renewing streaming session")
		}
		return nil
	}
}

// handle dispatches a message received on account/{account}/vehicles/{vin}/{category}
func (v *Connector) handle(topic string, payload []byte) {
	segments := strings.Split(topic, "/")
	if len(segments) < 5 || segments[2] != "vehicles" {
		v.log.DEBUG.Println("unexpected topic")
		return
	}

	signals, err := ParseSignals(payload)
	if err != nil {
		v.log.ERROR.Printf("%s: %v", segments[4], err)
		return
	}

	// values are personal data, only the amount is logged
	v.log.TRACE.Printf("recv %s: %d signals", segments[4], len(signals))

	v.mu.Lock()
	hs := v.handlers[strings.ToUpper(segments[3])]
	v.mu.Unlock()

	for _, h := range hs {
		h.fn(signals)
	}
}
