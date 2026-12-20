package config

import (
	"fmt"
	"time"
)

// HaConfig points at Home Assistant itself. Used to pull the list of people,
// so device names come from Home Assistant rather than from configuration.
type HaConfig struct {
	// Disabled by default; without a token there is nothing to pull.
	SyncEnabled bool `env:"HA_SYNC_ENABLED" envDefault:"false"`
	// e.g. ws://homeassistant.local:8123/api/websocket
	WSURL string `env:"HA_WS_URL"`
	// Long-lived access token, created in a Home Assistant user profile.
	Token        string        `env:"HA_TOKEN"`
	SyncInterval time.Duration `env:"HA_SYNC_INTERVAL" envDefault:"1h"`
}

func (cfg HaConfig) Validate() error {
	if !cfg.SyncEnabled {
		return nil
	}
	if cfg.WSURL == "" || cfg.Token == "" {
		return fmt.Errorf("HA_WS_URL and HA_TOKEN are required when HA_SYNC_ENABLED is set")
	}
	if cfg.SyncInterval < time.Minute {
		return fmt.Errorf("HA_SYNC_INTERVAL must be at least a minute")
	}
	return nil
}
