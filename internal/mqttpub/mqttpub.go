// Package mqttpub is a thin wrapper around the Paho MQTT client that
// handles availability (birth/last-will) and reconnects.
package mqttpub

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/mcapra/homeassistant-airtag/internal/config"
	"github.com/mcapra/homeassistant-airtag/internal/hass"
)

const (
	online  = "online"
	offline = "offline"
	timeout = 10 * time.Second
)

type Client struct {
	c                 mqtt.Client
	availabilityTopic string
}

// Connect dials the broker. onConnect runs after every successful
// (re)connect, after the "online" availability message is sent.
// Paho retries the initial connection and reconnects automatically.
func Connect(cfg config.MQTT, availabilityTopic string, log *slog.Logger, onConnect func()) *Client {
	cl := &Client{availabilityTopic: availabilityTopic}

	opts := mqtt.NewClientOptions().
		AddBroker(cfg.Broker).
		SetClientID(cfg.ClientID).
		SetUsername(cfg.Username).
		SetPassword(cfg.Password).
		SetCleanSession(true).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(10*time.Second).
		SetMaxReconnectInterval(time.Minute).
		SetWill(availabilityTopic, offline, 1, true).
		SetOnConnectHandler(func(c mqtt.Client) {
			log.Info("connected to MQTT broker", "broker", cfg.Broker)
			t := c.Publish(availabilityTopic, 1, true, online)
			if t.WaitTimeout(timeout) && t.Error() != nil {
				log.Error("publish availability", "err", t.Error())
			}
			onConnect()
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			log.Warn("lost MQTT connection; reconnecting", "err", err)
		})

	cl.c = mqtt.NewClient(opts)
	// With ConnectRetry enabled, Connect keeps trying in the background, so
	// a broker that is down at startup is not fatal. Give a reachable
	// broker a moment so the first poll can publish straight away.
	cl.c.Connect().WaitTimeout(5 * time.Second)
	return cl
}

// Publish sends a message with QoS 1 and waits for the broker to accept it.
func (cl *Client) Publish(m hass.Message) error {
	if !cl.c.IsConnectionOpen() {
		return errors.New("not connected to MQTT broker")
	}
	var payload any = m.Payload
	if m.Payload == nil {
		payload = []byte{} // empty retained message deletes the topic
	}
	t := cl.c.Publish(m.Topic, 1, m.Retain, payload)
	if !t.WaitTimeout(timeout) {
		return fmt.Errorf("publish %s: timed out", m.Topic)
	}
	return t.Error()
}

// Close marks the bridge offline and disconnects.
func (cl *Client) Close() {
	if cl.c.IsConnectionOpen() {
		cl.c.Publish(cl.availabilityTopic, 1, true, offline).WaitTimeout(timeout)
	}
	cl.c.Disconnect(1000)
}
