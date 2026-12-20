package mqttx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/MuaazTasawar/watt/backend/internal/config"
)

// Handler receives messages for a subscription.
type Handler func(topic string, payload []byte)

// AckHandler also receives ack, to call once the message is safely dealt with.
// The broker redelivers messages that were never acknowledged.
type AckHandler func(topic string, payload []byte, ack func())

// Will is an optional last-will message the broker publishes if the client
// disappears without a clean disconnect.
type Will struct {
	Topic    string
	Payload  []byte
	Retained bool
}

// Options configures Connect.
type Options struct {
	ClientID string
	// PersistentSession keeps the session on the broker while this client is
	// offline: subscriptions survive and QoS 1 messages are queued and
	// redelivered on reconnect. Requires a stable ClientID.
	PersistentSession bool
	Will              *Will
	// OnConnect runs after every (re)connect, e.g. to publish an "online" status.
	OnConnect func()
}

// Client is a reconnecting MQTT client that restores its subscriptions after
// every reconnect.
type Client struct {
	c      paho.Client
	logger *slog.Logger

	mu   sync.Mutex
	subs map[string]subscription
}

type subscription struct {
	qos     byte
	handler AckHandler
}

// Connect dials the broker, retrying until ctx is cancelled.
func Connect(ctx context.Context, cfg config.MQTT, opts Options, logger *slog.Logger) (*Client, error) {
	cl := &Client{logger: logger.With("component", "mqtt"), subs: map[string]subscription{}}

	po := paho.NewClientOptions().
		AddBroker(cfg.URL).
		SetClientID(opts.ClientID).
		SetUsername(cfg.Username).
		SetPassword(cfg.Password).
		SetCleanSession(!opts.PersistentSession).
		SetKeepAlive(30 * time.Second).
		SetPingTimeout(10 * time.Second).
		SetConnectTimeout(10 * time.Second).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(2 * time.Second).
		SetMaxReconnectInterval(30 * time.Second).
		SetOrderMatters(false).
		SetAutoAckDisabled(true) // acknowledged after handling, see Subscribe
	if opts.Will != nil {
		po.SetBinaryWill(opts.Will.Topic, opts.Will.Payload, 1, opts.Will.Retained)
	}
	po.SetOnConnectHandler(func(paho.Client) {
		cl.logger.Info("connected to broker", "url", cfg.URL)
		cl.resubscribe()
		if opts.OnConnect != nil {
			go opts.OnConnect()
		}
	})
	po.SetConnectionLostHandler(func(_ paho.Client, err error) {
		cl.logger.Warn("broker connection lost", "err", err)
	})

	cl.c = paho.NewClient(po)
	tok := cl.c.Connect()
	select {
	case <-tok.Done():
		if err := tok.Error(); err != nil {
			return nil, fmt.Errorf("mqtt connect: %w", err)
		}
	case <-ctx.Done():
		cl.c.Disconnect(0)
		return nil, ctx.Err()
	}
	return cl, nil
}

// Subscribe registers a handler; it is re-applied automatically on reconnect.
// Messages are acknowledged when the handler returns.
func (cl *Client) Subscribe(topic string, qos byte, h Handler) error {
	return cl.SubscribeManualAck(topic, qos, func(topic string, payload []byte, ack func()) {
		h(topic, payload)
		ack()
	})
}

// SubscribeManualAck is Subscribe for handlers that acknowledge themselves,
// possibly later and from another goroutine.
func (cl *Client) SubscribeManualAck(topic string, qos byte, h AckHandler) error {
	cl.mu.Lock()
	cl.subs[topic] = subscription{qos: qos, handler: h}
	cl.mu.Unlock()
	if !cl.c.IsConnectionOpen() {
		return nil // applied by resubscribe() once connected
	}
	return cl.subscribe(topic, qos, h)
}

func (cl *Client) subscribe(topic string, qos byte, h AckHandler) error {
	tok := cl.c.Subscribe(topic, qos, func(_ paho.Client, m paho.Message) {
		h(m.Topic(), m.Payload(), m.Ack)
	})
	if !tok.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("subscribe %s: timeout", topic)
	}
	return tok.Error()
}

func (cl *Client) resubscribe() {
	cl.mu.Lock()
	subs := make(map[string]subscription, len(cl.subs))
	for t, s := range cl.subs {
		subs[t] = s
	}
	cl.mu.Unlock()
	for t, s := range subs {
		if err := cl.subscribe(t, s.qos, s.handler); err != nil {
			cl.logger.Error("resubscribe failed", "topic", t, "err", err)
		}
	}
}

// ErrNotConnected is returned by Publish while the broker is unreachable.
var ErrNotConnected = errors.New("mqtt not connected")

// Publish sends payload and waits for the broker's acknowledgement (QoS 1).
func (cl *Client) Publish(ctx context.Context, topic string, qos byte, retained bool, payload []byte) error {
	if !cl.c.IsConnectionOpen() {
		return ErrNotConnected
	}
	tok := cl.c.Publish(topic, qos, retained, payload)
	select {
	case <-tok.Done():
		return tok.Error()
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return fmt.Errorf("publish %s: timeout", topic)
	}
}

// Connected reports whether the connection is currently up.
func (cl *Client) Connected() bool { return cl.c.IsConnectionOpen() }

// Close disconnects cleanly (the broker will not publish the will).
func (cl *Client) Close() { cl.c.Disconnect(500) }
