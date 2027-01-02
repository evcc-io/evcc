package cardata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
	pluginmqtt "github.com/evcc-io/evcc/plugin/mqtt"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"golang.org/x/oauth2"
)

// MqttConnector is the shared streaming connection of a BMW account or local broker topic.
// The BMW stream is connected while at least one vehicle is subscribed.
type MqttConnector struct {
	mu            sync.RWMutex
	log           *util.Logger
	subscriptions map[string][]subscription
	run           func(context.Context) // nil if not controlled by subscriptions
	cancel        context.CancelFunc
	done          chan struct{}
}

// subscription connects the handler to a single receiver through an unbounded queue
type subscription struct {
	in  chan StreamingMessage
	out <-chan StreamingMessage
}

// queued forwards in to the returned channel through an unbounded fifo queue, so that
// a busy receiver cannot block the mqtt handler. Closing in drains the queue, then closes out.
func queued(in <-chan StreamingMessage) <-chan StreamingMessage {
	out := make(chan StreamingMessage)

	go func() {
		defer close(out)

		var queue []StreamingMessage

		for in != nil || len(queue) > 0 {
			var send chan<- StreamingMessage
			var next StreamingMessage

			if len(queue) > 0 {
				send, next = out, queue[0]
			}

			select {
			case msg, ok := <-in:
				if !ok {
					in = nil
					continue
				}
				queue = append(queue, msg)

			case send <- next:
				queue = queue[1:]
			}
		}
	}()

	return out
}

var (
	mqttMu          sync.Mutex
	mqttConnections = make(map[string]*MqttConnector)
)

// NewMqttConnector returns the shared connector for the client id
func NewMqttConnector(log *util.Logger, clientID string, ts oauth2.TokenSource) *MqttConnector {
	return connector(log, clientID, func(v *MqttConnector) {
		if !testing.Testing() {
			v.run = func(ctx context.Context) { pluginmqtt.RunWithToken(ctx, log, ts, v.runMqtt) }
		}
	})
}

// NewBrokerConnector creates a connector that reads the unmodified CarData stream from a local broker
func NewBrokerConnector(ctx context.Context, log *util.Logger, cc pluginmqtt.Config, topic string) *MqttConnector {
	// prefix keeps broker connectors apart from BMW connectors keyed by client id
	key := fmt.Sprintf("broker:%s.%s:%s:%s", cc.Broker, cc.User, cc.Password, topic)
	return connector(log, key, func(v *MqttConnector) {
		if !testing.Testing() {
			go v.runBroker(ctx, cc, topic)
		}
	})
}

// connector returns the shared connector for key, calling setup for a new one
func connector(log *util.Logger, key string, setup func(*MqttConnector)) *MqttConnector {
	mqttMu.Lock()
	defer mqttMu.Unlock()

	if conn, ok := mqttConnections[key]; ok {
		return conn
	}

	v := &MqttConnector{
		log:           log,
		subscriptions: make(map[string][]subscription),
	}
	setup(v)

	mqttConnections[key] = v

	return v
}

// start runs the connection, must be called with lock held
func (v *MqttConnector) start() {
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel

	prev := v.done
	done := make(chan struct{})
	v.done = done

	go func() {
		defer close(done)

		// BMW allows a single connection, wait for a stopped one to disconnect
		if prev != nil {
			<-prev
		}

		v.run(ctx)
	}()
}

// runBroker retries until the broker is first reached, the mqtt client reconnects and resubscribes on its own afterwards
func (v *MqttConnector) runBroker(ctx context.Context, cc pluginmqtt.Config, topic string) {
	bo := backoff.NewExponentialBackOff(backoff.WithInitialInterval(time.Second), backoff.WithMaxInterval(time.Minute), backoff.WithMaxElapsedTime(0))

	client, err := backoff.RetryNotifyWithData(func() (*pluginmqtt.Client, error) {
		return pluginmqtt.RegisteredClientOrDefault(v.log, cc)
	}, backoff.WithContext(bo, ctx), func(err error, _ time.Duration) {
		v.log.ERROR.Println(err)
	})
	if err != nil {
		return
	}

	// listener stays registered and is resubscribed on reconnect, so retrying would duplicate it
	if err := client.Listen(topic, v.brokerHandler); err != nil {
		v.log.ERROR.Println(err)
	}
}

func (v *MqttConnector) Subscribe(vin string) <-chan StreamingMessage {
	v.mu.Lock()
	defer v.mu.Unlock()

	vin = strings.ToUpper(vin)

	sub := subscription{in: make(chan StreamingMessage)}
	sub.out = queued(sub.in)

	v.subscriptions[vin] = append(v.subscriptions[vin], sub)
	v.log.DEBUG.Printf("mqtt subscribe: %s (%d active subscribers)", vin, len(v.subscriptions[vin]))

	if v.run != nil && v.cancel == nil {
		v.start()
	}

	return sub.out
}

func (v *MqttConnector) Unsubscribe(vin string, ch <-chan StreamingMessage) {
	v.mu.Lock()
	defer v.mu.Unlock()

	vin = strings.ToUpper(vin)

	subs := v.subscriptions[vin]

	i := slices.IndexFunc(subs, func(sub subscription) bool { return sub.out == ch })
	if i < 0 {
		return
	}

	// queued messages are delivered before out is closed
	close(subs[i].in)

	if subs = slices.Delete(subs, i, i+1); len(subs) == 0 {
		delete(v.subscriptions, vin)
	} else {
		v.subscriptions[vin] = subs
	}

	if len(v.subscriptions) == 0 && v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
}

func (v *MqttConnector) runMqtt(ctx context.Context, token *oauth2.Token) error {
	gcid := TokenExtra(token, "gcid")
	idToken := TokenExtra(token, "id_token")

	v.log.DEBUG.Printf("connect streaming (using gcid %s, id_token %s, valid: %v)", gcid, idToken, token.Expiry.Round(time.Second))

	u, err := url.Parse(StreamingURL)
	if err != nil {
		return err
	}

	timeout := 30 * time.Second
	topic := fmt.Sprintf("%s/+", gcid)
	errC := make(chan error, 1)

	return pluginmqtt.Session(ctx, autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{u},
		KeepAlive:                     30,
		CleanStartOnInitialConnection: true,
		ConnectTimeout:                timeout,
		ConnectUsername:               gcid,
		ConnectPassword:               []byte(idToken),
		// the broker drops the subscription when the connection is lost
		OnConnectionUp: func(cm *autopaho.ConnectionManager, _ *paho.Connack) {
			go func() {
				if _, err := cm.Subscribe(ctx, &paho.Subscribe{
					Subscriptions: []paho.SubscribeOptions{{Topic: topic}},
				}); err != nil {
					select {
					case errC <- fmt.Errorf("subscribe: %w", err):
					default:
					}
					return
				}

				v.log.DEBUG.Println("connected streaming")
			}()
		},
		ClientConfig: paho.ClientConfig{
			PacketTimeout: timeout,
			OnPublishReceived: pluginmqtt.OnPublish(func(m *paho.Publish) {
				v.handler(m.Topic, m.Payload)
			}),
		},
	}, timeout, token.Expiry, errC)
}

func (v *MqttConnector) handler(topic string, payload []byte) {
	var res StreamingMessage
	if err := json.Unmarshal(payload, &res); err != nil {
		v.log.ERROR.Println(topic, string(payload), err)
		return
	}

	v.log.TRACE.Printf("recv %s: %s", topic, string(payload))

	v.dispatch(res)
}

// brokerHandler skips foreign payloads quietly since a local broker topic may carry more than CarData envelopes
func (v *MqttConnector) brokerHandler(payload string) {
	var res StreamingMessage
	if err := json.Unmarshal([]byte(payload), &res); err != nil || res.Vin == "" || len(res.Data) == 0 {
		v.log.DEBUG.Printf("skip invalid message: %s", request.Truncate(payload))
		return
	}

	v.dispatch(res)
}

func (v *MqttConnector) dispatch(res StreamingMessage) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	for _, sub := range v.subscriptions[strings.ToUpper(res.Vin)] {
		sub.in <- res
	}
}
