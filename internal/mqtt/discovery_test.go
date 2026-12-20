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
			attr:      &ent.Attribute{AttributeName: "sick_leave"},
			expected:  "switch.dave_sick_leave",
		},
		{
			name:      "entity_slug wins when the name never matched",
			component: ComponentSwitch,
			slug:      "dave",
			attr:      &ent.Attribute{AttributeName: "automation_disabled", EntitySlug: "automations_disabled"},
			expected:  "switch.dave_automations_disabled",
		},
		{
			name:      "the domain follows the component",
			component: ComponentSensor,
			slug:      "dave",
			attr:      &ent.Attribute{AttributeName: "benefit_money"},
			expected:  "sensor.dave_benefit_money",
		},
		{
			name:      "no slug yet: let Home Assistant choose, as before",
			component: ComponentSwitch,
			slug:      "",
			attr:      &ent.Attribute{AttributeName: "sick_leave"},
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

// The name shown in Home Assistant is derived from the attribute name unless
// the attribute carries one of its own.
func TestDisplayNameOverridesTheDerivedName(t *testing.T) {
	t.Run("derived from the attribute name, in title case", func(t *testing.T) {
		a := &ent.Attribute{UserID: "u", AttributeName: "lights_out_time", Writable: true}
		_, cfg := buildDiscovery(a, "Alice", "alice", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
		if cfg["name"] != "Alice - Lights Out Time" {
			t.Errorf("want the person and every word capitalised, got %v", cfg["name"])
		}
	})

	t.Run("display_name replaces the derived part only", func(t *testing.T) {
		a := &ent.Attribute{UserID: "u", AttributeName: "sick_leave", DisplayName: "Болеет", Writable: true}
		_, cfg := buildDiscovery(a, "Dave Hornigan", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
		if cfg["name"] != "Dave Hornigan - Болеет" {
			t.Errorf("want the person kept, got %v", cfg["name"])
		}
	})

	// The name already carries the person, so Home Assistant must not add the
	// device name on top of it.
	t.Run("home assistant does not prepend the device", func(t *testing.T) {
		a := &ent.Attribute{UserID: "u", AttributeName: "sick_leave", Writable: true}
		_, cfg := buildDiscovery(a, "Dave Hornigan", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
		if cfg["has_entity_name"] != false {
			t.Errorf("has_entity_name must be false, got %v", cfg["has_entity_name"])
		}
	})
}

// The moment is built in Home Assistant, not here: it knows the house's zone,
// and a moment built here would freeze today's offset into a retained state.
func TestReadOnlyTimeLetsHomeAssistantBuildTheMoment(t *testing.T) {
	a := &ent.Attribute{
		UserID:        "u",
		AttributeName: "sleep_time",
		Writable:      false,
		JSONValue:     map[string]interface{}{"time": "21:00:00"},
	}
	c, cfg := buildDiscovery(a, "Dave", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
	if c != ComponentSensor {
		t.Fatalf("want a sensor, got %s", c)
	}
	if cfg["value_template"] != "{{ today_at(value_json.time).isoformat() }}" {
		t.Errorf("want today_at in the template, got %v", cfg["value_template"])
	}
	if cfg["device_class"] != "timestamp" {
		t.Errorf("want the timestamp device class, got %v", cfg["device_class"])
	}
}

// A writable time is a time entity, which takes a bare clock and no template.
func TestWritableTimeKeepsThePlainTemplate(t *testing.T) {
	a := &ent.Attribute{
		UserID:        "u",
		AttributeName: "sleep_time",
		Writable:      true,
		JSONValue:     map[string]interface{}{"time": "21:00:00"},
	}
	c, cfg := buildDiscovery(a, "Dave", "dave", topics{discoveryPrefix: "homeassistant", prefix: "attrs"})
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
