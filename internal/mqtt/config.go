// Package mqtt connects the node to an MQTT broker, so that applications can
// exchange text messages with radios, alert them, query them and have text
// spoken on air (docs/mqtt.md).
package mqtt

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Config is the "mqtt" section of the node configuration.
type Config struct {
	Enabled  bool   `json:"enabled"`
	Broker   string `json:"broker"` // tcp://host:1883 or ssl://host:8883
	Username string `json:"username"`
	Password string `json:"password"`
	Topic    string `json:"topic"` // first part of every topic
	// TLSInsecure accepts any broker certificate (self-signed brokers).
	TLSInsecure bool `json:"tlsInsecure"`
}

// Defaults returns the settings of a new node.
func Defaults() Config { return Config{Topic: "dmr"} }

var schemes = []string{"tcp", "mqtt", "ssl", "tls", "mqtts", "ws", "wss"}

// brokerURL adds the scheme when only a host is given.
func brokerURL(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "tcp://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || !slices.Contains(schemes, u.Scheme) {
		return nil, errors.New("mqtt.broker must look like tcp://host:1883 or ssl://host:8883")
	}
	if u.User != nil {
		return nil, errors.New("mqtt.broker: enter user name and password in their own fields")
	}
	if u.Port() == "" && u.Scheme != "ws" && u.Scheme != "wss" {
		port := "1883"
		if u.Scheme != "tcp" && u.Scheme != "mqtt" {
			port = "8883"
		}
		u.Host += ":" + port
	}
	return u, nil
}

// base is the topic prefix without surrounding slashes.
func (c Config) base() string { return strings.Trim(strings.TrimSpace(c.Topic), "/") }

// Validate checks the settings; a disabled section may be incomplete.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	if _, err := brokerURL(c.Broker); err != nil {
		return err
	}
	if b := c.base(); b == "" || strings.ContainsAny(b, "+#\x00") || strings.HasPrefix(b, "$") {
		return errors.New("mqtt.topic must not be empty, contain + or #, or start with $")
	}
	return nil
}
