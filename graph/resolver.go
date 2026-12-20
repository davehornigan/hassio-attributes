package graph

import (
	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/internal/ha"
	"github.com/davehornigan/hassio-attributes/internal/mqtt"
)

type Resolver struct {
	Client *ent.Client
	// Syncer is nil when HA_SYNC_ENABLED is off: syncUsers then fails loudly
	// instead of pretending to work.
	Syncer *ha.Syncer
	// Publisher is nil when MQTT is off.
	Publisher *mqtt.Publisher
}
