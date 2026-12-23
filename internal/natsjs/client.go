package natsjs

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	StreamName          = "NOTIFICATIONS"
	StreamPrefix        = "notifications.inbound"
	StreamSubject       = StreamPrefix + ".>"
	TenantSubjectPrefix = StreamPrefix + "."
	ConsumerName        = "notify-inbound"
)

type Client struct {
	NC *nats.Conn
	JS jetstream.JetStream
}

func Connect(url, name string) (*Client, error) {
	nc, err := nats.Connect(url,
		nats.Name(name),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("nats connect: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("jetstream: %w", err)
	}
	return &Client{NC: nc, JS: js}, nil
}

func (c *Client) Close() {
	if c == nil || c.NC == nil {
		return
	}
	c.NC.Close()
}

func (c *Client) EnsureStream(ctx context.Context) error {
	_, err := c.JS.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      StreamName,
		Subjects:  []string{StreamSubject},
		Retention: jetstream.LimitsPolicy,
		Storage:   jetstream.FileStorage,
		MaxAge:    7 * 24 * time.Hour,
	})
	return err
}
