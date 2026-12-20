package config

import "fmt"

// MqttConfig drives the Home Assistant MQTT discovery publisher.
//
// Disabled by default: the REST poll in packages/people is still the source of
// truth, so an instance that is not explicitly told to publish stays silent.
type MqttConfig struct {
	Enabled   bool   `env:"MQTT_ENABLED" envDefault:"false"`
	BrokerURL string `env:"MQTT_BROKER_URL"`
	Username  string `env:"MQTT_USERNAME"`
	Password  string `env:"MQTT_PASSWORD"`

	// Must match the MQTT integration in Home Assistant; "homeassistant"
	// unless it was overridden there.
	DiscoveryPrefix string `env:"MQTT_DISCOVERY_PREFIX" envDefault:"homeassistant"`
	// Everything this service owns lives under this prefix.
	TopicPrefix string `env:"MQTT_TOPIC_PREFIX" envDefault:"hassio-attributes"`
	ClientID    string `env:"MQTT_CLIENT_ID" envDefault:"hassio-attributes"`
}

func (cfg MqttConfig) Validate() error {
	if !cfg.Enabled {
		return nil
	}
	if cfg.BrokerURL == "" {
		return fmt.Errorf("MQTT_BROKER_URL is required when MQTT_ENABLED is set")
	}
	if cfg.DiscoveryPrefix == "" || cfg.TopicPrefix == "" {
		return fmt.Errorf("MQTT_DISCOVERY_PREFIX and MQTT_TOPIC_PREFIX must not be empty")
	}
	return nil
}
