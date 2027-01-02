package mqtt

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
	"github.com/eclipse/paho.golang/paho/session"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"golang.org/x/sync/semaphore"
)

// Instance is the paho Mqtt client singleton
var Instance *Client

const parallelInflightLimit int64 = 32

// cleanupMaxDuration stops Cleanup from blocking forever on brokers that never
// stop delivering non-empty messages for the cleaned topic
const cleanupMaxDuration = 30 * time.Second

// ClientID created unique mqtt client id
func ClientID() string {
	return fmt.Sprintf("evcc-%d", rand.Int32())
}

// Config is the public configuration
type Config struct {
	Broker     string `json:"broker"`
	User       string `json:"user"`
	Password   string `json:"password"`
	ClientID   string `json:"clientID"`
	Insecure   bool   `json:"insecure"`
	CaCert     string `json:"caCert"`
	ClientCert string `json:"clientCert"`
	ClientKey  string `json:"clientKey"`
}

// Client encapsulates mqtt publish/subscribe functions
type Client struct {
	log      *util.Logger
	mux      sync.Mutex
	client   *autopaho.ConnectionManager
	router   *paho.StandardRouter
	broker   string
	Qos      byte
	listener map[string][]*func(string) // topics without listeners keep an empty entry
	inflight *semaphore.Weighted

	connMu     sync.Mutex
	connCtx    context.Context
	connCancel context.CancelFunc
}

type Option func(*autopaho.ClientConfig)

const secure = "tls://"

// NewClient creates new Mqtt publisher
func NewClient(log *util.Logger, broker, user, password, clientID string, qos byte, insecure bool, caCert, clientCert, clientKey string, opts ...Option) (*Client, error) {
	broker, isSecure := strings.CutPrefix(broker, secure)

	// strip schema as it breaks net.SplitHostPort
	broker = util.DefaultPort(broker, 1883)
	if isSecure {
		broker = secure + broker
	} else if !strings.Contains(broker, "://") {
		broker = "mqtt://" + broker
	}

	u, err := url.Parse(broker)
	if err != nil {
		return nil, fmt.Errorf("invalid broker: %w", err)
	}

	mc := &Client{
		log:      log.With(util.PluginKey, "mqtt"),
		router:   paho.NewStandardRouter(),
		broker:   u.String(),
		Qos:      qos,
		listener: make(map[string][]*func(string)),
		inflight: semaphore.NewWeighted(parallelInflightLimit),
	}

	tlsConfig := &tls.Config{
		InsecureSkipVerify: insecure,
	}
	if caCert != "" {
		caCertPool := x509.NewCertPool()
		if ok := caCertPool.AppendCertsFromPEM([]byte(caCert)); !ok {
			return nil, fmt.Errorf("failed to add ca cert to cert pool")
		}
		tlsConfig.RootCAs = caCertPool
	}
	if clientCert != "" && clientKey != "" {
		clientKeyPair, err := tls.X509KeyPair([]byte(clientCert), []byte(clientKey))
		if err != nil {
			return nil, fmt.Errorf("failed to add client cert: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{clientKeyPair}
	}

	// session expiry is left at 0, so every connection starts without broker-side subscriptions
	cfg := autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{u},
		TlsCfg:                        tlsConfig,
		KeepAlive:                     30,
		CleanStartOnInitialConnection: true,
		ConnectTimeout:                request.Timeout,
		ConnectUsername:               user,
		ConnectPassword:               []byte(password),
		OnConnectionUp:                mc.ConnectionHandler,
		OnConnectionDown: func() bool {
			mc.cancelConnContext()
			return true
		},
		ClientConfig: paho.ClientConfig{
			ClientID:      clientID,
			PacketTimeout: request.Timeout,
			OnPublishReceived: OnPublish(func(msg *paho.Publish) {
				mc.router.Route(msg.Packet())
			}),
			OnClientError: func(err error) {
				log.ERROR.Printf("%s connection lost: %v", mc.broker, err)
			},
			OnServerDisconnect: func(d *paho.Disconnect) {
				log.ERROR.Printf("%s connection lost: disconnected by broker (reason %d)", mc.broker, d.ReasonCode)
			},
		},
	}

	// additional options
	for _, o := range opts {
		o(&cfg)
	}

	log.INFO.Printf("connecting %s at %s", clientID, mc.broker)

	client, err := Connect(context.Background(), cfg, request.Timeout)
	if err != nil {
		return nil, fmt.Errorf("error connecting: %w", err)
	}

	mc.client = client

	return mc, nil
}

// Close disconnects from the broker and stops reconnecting
func (m *Client) Close() error {
	ctx, cancel := timeout()
	defer cancel()

	return m.client.Disconnect(ctx)
}

// receiveMaximum limits unacknowledged incoming QoS 1/2 messages. paho sizes a
// buffer per connection by it, unset that is 65535 slots or 512 KiB per reconnect.
const receiveMaximum uint16 = 128

// setReceiveMaximum is the CONNECT packet builder
func setReceiveMaximum(cp *paho.Connect, _ *url.URL) (*paho.Connect, error) {
	if cp.Properties == nil {
		cp.Properties = &paho.ConnectProperties{}
	}
	cp.Properties.ReceiveMaximum = new(receiveMaximum)
	return cp, nil
}

// reconnectBackoff delays reconnecting after a connection that dropped soon after it came up,
// e.g. when another client with the same id takes over the session. autopaho reconnects
// such a connection without delay, as it only backs off after failed attempts.
type reconnectBackoff struct {
	mu sync.Mutex
	up time.Time
	bo *backoff.ExponentialBackOff
}

const (
	shortLivedConnection = 10 * time.Second
	maxReconnectDelay    = 10 * time.Minute
	retryDelay           = 10 * time.Second // autopaho default between failed attempts
)

func newReconnectBackoff() *reconnectBackoff {
	return &reconnectBackoff{bo: backoff.NewExponentialBackOff(
		backoff.WithInitialInterval(time.Second),
		backoff.WithMultiplier(2),
		backoff.WithRandomizationFactor(0), // jitter would exceed the max interval
		backoff.WithMaxInterval(maxReconnectDelay),
		backoff.WithMaxElapsedTime(0),
	)}
}

func (b *reconnectBackoff) connected() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.up = time.Now()
}

func (b *reconnectBackoff) next(attempt int) time.Duration {
	if attempt > 0 {
		return retryDelay
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.up.IsZero() && time.Since(b.up) < shortLivedConnection {
		return b.bo.NextBackOff()
	}

	b.bo.Reset()
	return 0
}

// Connect returns the connection once the broker is reached, failing on the first connect error
func Connect(ctx context.Context, cfg autopaho.ClientConfig, timeout time.Duration) (*autopaho.ConnectionManager, error) {
	cfg.ConnectPacketBuilder = setReceiveMaximum

	rb := newReconnectBackoff()
	cfg.ReconnectBackoff = rb.next

	up := cfg.OnConnectionUp
	cfg.OnConnectionUp = func(cm *autopaho.ConnectionManager, ack *paho.Connack) {
		rb.connected()
		if up != nil {
			up(cm, ack)
		}
	}

	errC := make(chan error, 1)
	cfg.OnConnectError = func(err error) {
		select {
		case errC <- err:
		default:
		}
	}

	cm, err := autopaho.NewConnection(ctx, cfg)
	if err != nil {
		return nil, err
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	upC := make(chan error, 1)
	go func() { upC <- cm.AwaitConnection(waitCtx) }()

	select {
	case err = <-upC:
	case err = <-errC:
	}

	if err != nil {
		// stop the connection manager, it retries forever otherwise
		go func() { _ = cm.Disconnect(context.Background()) }()

		// a 3.1.1-only broker answers with a CONNACK lacking MQTT 5 properties, or just hangs up
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = fmt.Errorf("%w: broker closed the connection, it may not support MQTT 5", err)
		}

		return nil, err
	}

	return cm, nil
}

// OnPublish adapts handler to the client config's publish callbacks
func OnPublish(handler func(*paho.Publish)) []func(paho.PublishReceived) (bool, error) {
	return []func(paho.PublishReceived) (bool, error){
		func(pr paho.PublishReceived) (bool, error) {
			handler(pr.Packet)
			return true, nil
		},
	}
}

// timeout returns a context limiting a single broker request
func timeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), request.Timeout)
}

// connContext returns a context that is cancelled on disconnect and replaced
// on every reconnect. Pending publishes use it to bail out if the connection
// that scheduled them has gone away.
func (m *Client) connContext() context.Context {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.connCtx == nil {
		return context.Background()
	}
	return m.connCtx
}

func (m *Client) renewConnContext() {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.connCancel != nil {
		m.connCancel()
	}
	m.connCtx, m.connCancel = context.WithCancel(context.Background())
}

func (m *Client) cancelConnContext() {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.connCancel != nil {
		m.connCancel()
	}
}

// ConnectionHandler restores listeners
func (m *Client) ConnectionHandler(_ *autopaho.ConnectionManager, _ *paho.Connack) {
	m.log.DEBUG.Printf("%s connected", m.broker)
	m.renewConnContext()
	ctx := m.connContext()

	m.mux.Lock()
	topics := make([]string, 0, len(m.listener))
	for topic, listeners := range m.listener {
		if len(listeners) > 0 {
			topics = append(topics, topic)
		}
	}
	m.mux.Unlock()

	// Resubscribe sequentially to avoid bursting the broker right after reconnect.
	go m.resubscribe(ctx, topics)
}

// resubscribe restores the subscriptions of the connection ctx belongs to
func (m *Client) resubscribe(ctx context.Context, topics []string) {
	for _, topic := range topics {
		// connection is gone, the next one resubscribes on its own
		if ctx.Err() != nil {
			return
		}

		m.log.DEBUG.Printf("%s subscribe %s", m.broker, topic)
		if err := m.subscribe(topic); err != nil {
			// the disconnect is reported before ctx is cancelled
			if ctx.Err() != nil || connectionLost(err) {
				return
			}
			m.log.ERROR.Printf("subscribe %s: %v", topic, err)
		}
	}
}

func connectionLost(err error) bool {
	return errors.Is(err, paho.ErrConnectionLost) ||
		errors.Is(err, autopaho.ConnectionDownError) ||
		errors.Is(err, session.ErrNoConnection)
}

// Cleanup recursively removes a topic
func (m *Client) Cleanup(topic string, retained bool) error {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()

	// callbacks hand topics to the loop below, so no delete runs after cleanup returns
	topics := make(chan string)
	done := make(chan struct{})

	statusTopic := topic + "/status"
	filter := topic + "/#"

	m.router.RegisterHandler(filter, func(msg *paho.Publish) {
		if len(msg.Payload) == 0 || msg.Topic == statusTopic {
			return
		}

		select {
		case topics <- msg.Topic:
		case <-done:
		}
	})
	defer m.router.UnregisterHandler(filter)

	if err := m.subscribe(filter); err != nil {
		close(done)
		return err
	}

	deadline := time.NewTimer(cleanupMaxDuration)
	defer deadline.Stop()

	// wait for cleanup to finish
wait:
	for {
		select {
		case t := <-topics:
			m.log.TRACE.Printf("delete: %s", t)
			// Delete synchronously at QoS 0 so the cleanup burst self-throttles
			// to one in-flight message at a time and avoids overwhelming the
			// broker (see #30086).
			ctx, cancel := timeout()
			_, _ = m.client.Publish(ctx, &paho.Publish{Topic: t, Retain: true})
			cancel()

			// reset timeout
			timer.Reset(time.Second)

		case <-timer.C:
			break wait

		case <-deadline.C:
			m.log.WARN.Printf("cleanup %s: broker still sending retained messages after %v, continuing", topic, cleanupMaxDuration)
			break wait
		}
	}

	// release blocked callbacks before unsubscribing, they hold up paho's message routing
	close(done)

	ctx, cancel := timeout()
	defer cancel()

	_, err := m.client.Unsubscribe(ctx, &paho.Unsubscribe{Topics: []string{filter}})
	return err
}

// Publish asynchronously publishes payload using client qos
func (m *Client) Publish(topic string, retained bool, payload string) {
	connCtx := m.connContext()
	go func() {
		ctx, cancel := context.WithTimeout(connCtx, request.Timeout)
		defer cancel()
		if err := m.inflight.Acquire(ctx, 1); err != nil {
			if connCtx.Err() == nil {
				m.log.ERROR.Printf("send %s: %v", topic, err)
			}
			return
		}
		defer m.inflight.Release(1)

		// Bail out if the connection that scheduled this publish has been lost.
		if connCtx.Err() != nil {
			return
		}

		m.log.TRACE.Printf("send %s: '%v'", topic, request.Truncate(payload))
		// limited by the packet timeout
		_, err := m.client.Publish(connCtx, &paho.Publish{Topic: topic, QoS: m.Qos, Retain: retained, Payload: []byte(payload)})
		if err != nil && connCtx.Err() == nil {
			m.log.ERROR.Printf("send: %s: %v", topic, err)
		}
	}()
}

// Listen attaches listener to slice of listeners for given topic until ctx is done
func (m *Client) Listen(ctx context.Context, topic string, callback func(string)) error {
	m.mux.Lock()
	_, registered := m.listener[topic]
	m.listener[topic] = append(m.listener[topic], &callback)
	m.mux.Unlock()

	context.AfterFunc(ctx, func() { m.unlisten(topic, &callback) })

	// registered outside the lock, the router holds its own lock while running handlers
	if !registered {
		m.router.RegisterHandler(topic, m.handler(topic))
	}

	if err := m.subscribe(topic); err != nil {
		return fmt.Errorf("subscribe: %s: %w", topic, err)
	}

	return nil
}

// unlisten removes the callback and unsubscribes a topic without listeners
func (m *Client) unlisten(topic string, callback *func(string)) {
	m.mux.Lock()
	// copy, since handler may still iterate the current slice
	m.listener[topic] = slices.DeleteFunc(slices.Clone(m.listener[topic]), func(cb *func(string)) bool { return cb == callback })
	unused := len(m.listener[topic]) == 0
	m.mux.Unlock()

	if !unused {
		return
	}

	ctx, cancel := timeout()
	defer cancel()

	if _, err := m.client.Unsubscribe(ctx, &paho.Unsubscribe{Topics: []string{topic}}); err != nil && !connectionLost(err) {
		m.log.DEBUG.Printf("unsubscribe %s: %v", topic, err)
	}

	// a listener added meanwhile may have subscribed before the unsubscribe
	m.mux.Lock()
	unused = len(m.listener[topic]) == 0
	m.mux.Unlock()

	if !unused {
		if err := m.subscribe(topic); err != nil && !connectionLost(err) {
			m.log.ERROR.Printf("subscribe %s: %v", topic, err)
		}
	}
}

// ListenSetter creates a /set listener that resets the payload after handling
func (m *Client) ListenSetter(topic string, callback func(string) error) error {
	topic += "/set"
	err := m.Listen(context.Background(), topic, func(payload string) {
		if err := callback(payload); err != nil {
			m.log.ERROR.Printf("set %s: %v", topic, err)
		}
		m.Publish(topic, true, "")
	})
	return err
}

// subscribe subscribes topic at the broker, failing if the broker refuses it
func (m *Client) subscribe(topic string) error {
	ctx, cancel := timeout()
	defer cancel()

	_, err := m.client.Subscribe(ctx, &paho.Subscribe{
		Subscriptions: []paho.SubscribeOptions{{Topic: topic, QoS: m.Qos}},
	})
	return err
}

// handler dispatches messages to the listeners of topic
func (m *Client) handler(topic string) paho.MessageHandler {
	return func(msg *paho.Publish) {
		payload := string(msg.Payload)
		m.log.TRACE.Printf("recv %s: '%v'", topic, request.Truncate(payload))
		if len(payload) > 0 {
			m.mux.Lock()
			callbacks := m.listener[topic]
			m.mux.Unlock()

			for _, cb := range callbacks {
				(*cb)(payload)
			}
		}
	}
}
