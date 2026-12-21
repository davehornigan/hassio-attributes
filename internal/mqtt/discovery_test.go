package mqtt

import (
	"testing"

	"github.com/davehornigan/hassio-attributes/ent"
)

// Home Assistant builds an entity id from the device and entity names unless
// the discovery payload carries default_entity_id. Dashboards and templates
// reference those ids, so the ones we publish must match the entities we
// replace. object_id used to do this and is no longer honoured, which is why
// the first attempt landed on switch.dave_hornigan_sick_leave.
func TestDefaultEntityIDMatchesTheEntitiesWeReplace(t *testing.T) {
	cases := []struct {
		name      string
		component Component
		slug      string
		attr      *ent.Attribute
		expected  string
	}{
		{
			name:      "entity id follows the attribute name",
			component: ComponentSwitch,
			slug:      "dave",
			attr:      &ent.Attribute{Name: "sick_leave"},
			expected:  "switch.dave_sick_leave",
		},
		{
			name:      "entity_slug wins when the name never matched",
			component: ComponentSwitch,
			slug:      "dave",
			attr:      &ent.Attribute{Name: "automation_disabled", EntitySlug: "automations_disabled"},
			expected:  "switch.dave_automations_disabled",
		},
		{
			name:      "the domain follows the component",
			component: ComponentSensor,
			slug:      "dave",
			attr:      &ent.Attribute{Name: "benefit_money"},
			expected:  "sensor.dave_benefit_money",
		},
		{
			name:      "no slug yet: let Home Assistant choose, as before",
			component: ComponentSwitch,
			slug:      "",
			attr:      &ent.Attribute{Name: "sick_leave"},
			expected:  "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := defaultEntityID(c.component, c.slug, c.attr); got != c.expected {
				t.Fatalf("want %q, got %q", c.expected, got)
			}
		})
	}
}

// heldFor builds the pair everything published works from: one person's row
// and the attribute that says what it holds.
func heldFor(a *ent.Attribute, value map[string]interface{}) held {
	return held{
		v: &ent.AttributeValue{UserID: "u", JSONValue: value},
		a: a,
	}
}

// The name shown in Home Assistant is derived from the attribute name unless
// the attribute carries one of its own.
func TestDisplayNameOverridesTheDerivedName(t *testing.T) {
	// Only the attribute's part belongs here: Home Assistant prepends the
	// device name itself and cannot be told not to, so repeating the person
	// would render as "Alice Alice - Lights Out Time".
	t.Run("derived from the attribute name, every word capitalised", func(t *testing.T) {
		h := heldFor(&ent.Attribute{Name: "lights_out_time", Writable: ptr(true)}, nil)
		_, cfg := buildDiscovery(h, "Alice", "alice", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
		if cfg["name"] != "Lights Out Time" {
			t.Errorf("want the attribute alone in title case, got %v", cfg["name"])
		}
	})

	t.Run("display_name wins", func(t *testing.T) {
		h := heldFor(&ent.Attribute{Name: "sick_leave", DisplayName: "Болеет", Writable: ptr(true)}, nil)
		_, cfg := buildDiscovery(h, "Dave Hornigan", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
		if cfg["name"] != "Болеет" {
			t.Errorf("want the display name alone, got %v", cfg["name"])
		}
	})

	// Sending it is pointless and misleading: MqttEntity hardcodes it.
	t.Run("has_entity_name is not sent", func(t *testing.T) {
		h := heldFor(&ent.Attribute{Name: "sick_leave", Writable: ptr(true)}, nil)
		_, cfg := buildDiscovery(h, "Dave Hornigan", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
		if _, ok := cfg["has_entity_name"]; ok {
			t.Errorf("home assistant ignores it, do not send it: %v", cfg["has_entity_name"])
		}
	})
}

// The moment is built in Home Assistant, not here: it knows the house's zone,
// and a moment built here would freeze today's offset into a retained state.
func TestReadOnlyTimeLetsHomeAssistantBuildTheMoment(t *testing.T) {
	h := heldFor(&ent.Attribute{Name: "sleep_time", Writable: ptr(false)},
		map[string]interface{}{"time": "21:00:00"})
	c, cfg := buildDiscovery(h, "Dave", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
	if c != ComponentSensor {
		t.Fatalf("want a sensor, got %s", c)
	}
	if cfg["value_template"] != "{{ today_at(value_json.value).isoformat() }}" {
		t.Errorf("want today_at in the template, got %v", cfg["value_template"])
	}
	if cfg["device_class"] != "timestamp" {
		t.Errorf("want the timestamp device class, got %v", cfg["device_class"])
	}
}

// A writable time is a time entity, which takes a bare clock and no template.
func TestWritableTimeKeepsThePlainTemplate(t *testing.T) {
	h := heldFor(&ent.Attribute{Name: "sleep_time", Writable: ptr(true)},
		map[string]interface{}{"time": "21:00:00"})
	c, cfg := buildDiscovery(h, "Dave", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
	if c != ComponentTime {
		t.Fatalf("want a time entity, got %s", c)
	}
	if cfg["value_template"] != "{{ value_json.value }}" {
		t.Errorf("want the plain template, got %v", cfg["value_template"])
	}
	if _, ok := cfg["device_class"]; ok {
		t.Errorf("a time entity takes no device class: %v", cfg["device_class"])
	}
}
