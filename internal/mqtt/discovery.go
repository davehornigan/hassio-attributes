package mqtt

import (
	"strings"

	"github.com/davehornigan/hassio-attributes/ent"
)

const (
	payloadAvailable    = "online"
	payloadNotAvailable = "offline"
	// Home Assistant stores a state as a string of at most 255 characters.
	maxTextLength = 255
)

// entityName turns attribute_name into something readable. Home Assistant
// prefixes it with the device name, so "sick_leave" shows up as "Dave Sick
// leave".
func entityName(attrName string) string {
	parts := strings.FieldsFunc(attrName, func(r rune) bool { return r == '_' || r == '-' })
	if len(parts) == 0 {
		return attrName
	}
	// Every word, not just the first: "lights_out_time" has always read
	// "Lights Out Time" on these cards.
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

// buildDiscovery renders the config payload for one attribute and reports the
// component it belongs to, which decides the discovery topic.
// defaultEntityID is the entity id Home Assistant should use when it first
// registers the entity. It must be a full id, domain included.
//
// Not object_id: Home Assistant deprecated that key and stopped honouring it,
// so a payload carrying it gets an id built from the device and entity names
// instead -- switch.dave_hornigan_sick_leave rather than the
// switch.dave_sick_leave the dashboards reference. Honoured on creation only:
// once the id is in the registry, changing this does nothing.
func defaultEntityID(c Component, userSlug string, a *ent.Attribute) string {
	if userSlug == "" {
		return ""
	}
	name := a.EntitySlug
	if name == "" {
		name = a.AttributeName
	}
	return string(c) + "." + userSlug + "_" + name
}

func buildDiscovery(a *ent.Attribute, deviceName, userSlug string, t topics) (Component, map[string]interface{}) {
	k := resolveKind(a)
	writable := a.Writable && writableSupported(k)
	c := component(k, writable)

	stateTopic := t.state(a.UserID, a.AttributeName)

	valueTemplate := "{{ value_json.value }}"
	switch {
	case k == kindBool:
		// Rendering a Python bool would yield True/False; HA wants ON/OFF.
		valueTemplate = "{{ 'ON' if value_json.value else 'OFF' }}"
	case k == kindTime && !writable:
		// A stored time of day is wall-clock time with no zone. The sensor
		// shows it through the timestamp device class, which wants a full
		// datetime, so Home Assistant builds the moment itself with today_at:
		// it is the one that knows which zone the house is in. Doing it here
		// would freeze today's offset into the state and move bedtime the day
		// the house changes zone.
		valueTemplate = "{{ today_at(value_json.time).isoformat() }}"
	}

	// The full name is ours, not Home Assistant's: with has_entity_name it
	// would join the device and the entity with a space, and these entities
	// have read "<Person> - <Attribute>" since long before MQTT.
	name := a.DisplayName
	if name == "" {
		name = entityName(a.AttributeName)
	}
	if deviceName != "" {
		name = deviceName + " - " + name
	}

	cfg := map[string]interface{}{
		"name": name,
		// The name above already carries the person, so Home Assistant must
		// not prepend the device name again.
		"has_entity_name":          false,
		"unique_id":                uniqueID(a.UserID, a.AttributeName),
		"state_topic":              stateTopic,
		"value_template":           valueTemplate,
		"json_attributes_topic":    stateTopic,
		"json_attributes_template": "{{ value_json | tojson }}",
		"availability_topic":       t.availability(),
		"payload_available":        payloadAvailable,
		"payload_not_available":    payloadNotAvailable,
		"device": map[string]interface{}{
			"identifiers":  []string{t.nodeID(a.UserID)},
			"name":         deviceName,
			"manufacturer": "hassio-attributes",
		},
	}

	if id := defaultEntityID(c, userSlug, a); id != "" {
		cfg["default_entity_id"] = id
	}
	if a.Icon != "" {
		cfg["icon"] = a.Icon
	}
	if a.Unit != "" {
		cfg["unit_of_measurement"] = a.Unit
	}
	if a.DeviceClass != "" {
		cfg["device_class"] = a.DeviceClass
	} else if c == ComponentSensor && k == kindTime {
		// A read-only time publishes a full datetime; timestamp is the device
		// class that renders it as a time of day instead of raw text. Set
		// here rather than per row so a migrated attribute does not depend on
		// somebody remembering to fill the column.
		cfg["device_class"] = "timestamp"
	}
	// state_class is what puts a numeric entity into long-term statistics, so
	// it only makes sense on a sensor.
	if a.StateClass != "" && c == ComponentSensor {
		cfg["state_class"] = a.StateClass
	}

	if writable {
		cfg["command_topic"] = t.command(a.UserID, a.AttributeName)
		// Report the value only once it has been stored, so a failed write
		// does not leave Home Assistant showing something the database does
		// not have.
		cfg["optimistic"] = false
		cfg["retain"] = false

		switch c {
		case ComponentNumber:
			if a.ValueMin != 0 || a.ValueMax != 0 {
				cfg["min"] = a.ValueMin
				cfg["max"] = a.ValueMax
			}
			if a.ValueStep != 0 {
				cfg["step"] = a.ValueStep
			}
		case ComponentText:
			cfg["max"] = maxTextLength
		}
	}

	return c, cfg
}
