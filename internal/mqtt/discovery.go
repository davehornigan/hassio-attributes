package mqtt

import (
	"strings"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/internal/attrs"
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
		name = a.Name
	}
	return string(c) + "." + userSlug + "_" + name
}

func buildDiscovery(h held, deviceName, userSlug string, t topics) (Component, map[string]interface{}) {
	a := h.a
	k := resolveKind(h)
	writable := attrs.Writable(h.v, a)
	c := component(k, writable)

	stateTopic := t.state(h.userID(), h.name())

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
		valueTemplate = "{{ today_at(value_json.value).isoformat() }}"
	}

	// The attribute's part only. Home Assistant puts the device name in front
	// of it, and that cannot be turned off: MqttEntity sets
	// _attr_has_entity_name = True in the class body, with no discovery option
	// to override it. Spelling the person here produced "Alice Alice - Lunch".
	name := a.DisplayName
	if name == "" {
		name = entityName(a.Name)
	}

	cfg := map[string]interface{}{
		"name":                     name,
		"unique_id":                uniqueID(h.userID(), h.name()),
		"state_topic":              stateTopic,
		"value_template":           valueTemplate,
		"json_attributes_topic":    stateTopic,
		"json_attributes_template": "{{ value_json | tojson }}",
		"availability_topic":       t.availability(),
		"payload_available":        payloadAvailable,
		"payload_not_available":    payloadNotAvailable,
		"device": map[string]interface{}{
			"identifiers":  []string{t.nodeID(h.userID())},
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
	// Set, and not set to nothing: ent spells an enum as a varchar without a
	// check constraint, so a row written before the vocabulary existed can
	// still hold "". Home Assistant does not accept that as a device class,
	// and an entity it refuses never appears.
	if a.DeviceClass != nil && *a.DeviceClass != "" {
		cfg["device_class"] = string(*a.DeviceClass)
	} else if c == ComponentSensor {
		// Set here rather than per row so a migrated attribute does not
		// depend on somebody remembering to fill the column.
		switch k {
		case kindTime, kindMoment:
			// Both publish a full moment; timestamp is the device class that
			// renders one as local time instead of raw text.
			cfg["device_class"] = "timestamp"
		case kindDate:
			cfg["device_class"] = "date"
		}
	}
	// state_class is what puts a numeric entity into long-term statistics, so
	// it only makes sense on a sensor.
	if a.StateClass != nil && *a.StateClass != "" && c == ComponentSensor {
		cfg["state_class"] = string(*a.StateClass)
	}

	if writable {
		cfg["command_topic"] = t.command(h.userID(), h.name())
		// Report the value only once it has been stored, so a failed write
		// does not leave Home Assistant showing something the database does
		// not have.
		cfg["optimistic"] = false
		cfg["retain"] = false

		switch c {
		case ComponentNumber:
			// Sent only when set: an unset bound must not reach Home
			// Assistant as zero, or a balance could not go negative.
			if a.ValueMin != nil {
				cfg["min"] = *a.ValueMin
			}
			if a.ValueMax != nil {
				cfg["max"] = *a.ValueMax
			}
			if a.ValueStep != nil {
				cfg["step"] = *a.ValueStep
			}
		case ComponentText:
			cfg["max"] = maxTextLength
		}
	}

	return c, cfg
}
